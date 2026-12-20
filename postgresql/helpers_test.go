package postgresql

import (
	"database/sql"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
)

func TestFindStringSubmatchMap(t *testing.T) {

	resultMap := findStringSubmatchMap(`(?si).*\$(?P<Body>.*)\$.*`, "aa $something_to_extract$ bb")

	assert.Equal(t,
		resultMap,
		map[string]string{
			"Body": "something_to_extract",
		},
	)
}

func TestQuoteTableName(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "simple table name",
			input:    "users",
			expected: `"users"`,
		},
		{
			name:     "table name with schema",
			input:    "test.users",
			expected: `"test"."users"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actual := quoteTableName(tt.input)
			if actual != tt.expected {
				t.Errorf("quoteTableName() = %v, want %v", actual, tt.expected)
			}
		})
	}
}

func TestArePrivilegesEqual(t *testing.T) {

	type PrivilegesTestObject struct {
		d         *schema.ResourceData
		granted   *schema.Set
		wanted    *schema.Set
		assertion bool
	}

	tt := []PrivilegesTestObject{
		{
			buildResourceData("database", t),
			buildPrivilegesSet("CONNECT", "CREATE", "TEMPORARY"),
			buildPrivilegesSet("ALL"),
			true,
		},
		{
			buildResourceData("database", t),
			buildPrivilegesSet("CREATE", "USAGE"),
			buildPrivilegesSet("USAGE"),
			false,
		},
		{
			buildResourceData("table", t),
			buildPrivilegesSet("SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES", "TRIGGER"),
			buildPrivilegesSet("ALL"),
			true,
		},
		{
			buildResourceData("table", t),
			buildPrivilegesSet("SELECT"),
			buildPrivilegesSet("SELECT, INSERT"),
			false,
		},
		{
			buildResourceData("schema", t),
			buildPrivilegesSet("CREATE", "USAGE"),
			buildPrivilegesSet("ALL"),
			true,
		},
		{
			buildResourceData("schema", t),
			buildPrivilegesSet("CREATE"),
			buildPrivilegesSet("ALL"),
			false,
		},
	}

	for _, configuration := range tt {
		err := configuration.d.Set("privileges", configuration.wanted)
		assert.NoError(t, err)
		equal := resourcePrivilegesEqual(configuration.granted, nil, configuration.d)
		assert.Equal(t, configuration.assertion, equal)
	}
}

func buildPrivilegesSet(grants ...any) *schema.Set {
	return schema.NewSet(schema.HashString, grants)
}

func buildResourceData(objectType string, t *testing.T) *schema.ResourceData {
	var testSchema = map[string]*schema.Schema{
		"object_type": {Type: schema.TypeString},
		"privileges": {
			Type: schema.TypeSet,
			Elem: &schema.Schema{Type: schema.TypeString},
			Set:  schema.HashString,
		},
	}

	m := make(map[string]any)
	m["object_type"] = objectType
	return schema.TestResourceDataRaw(t, testSchema, m)
}

func TestAdvisoryXactLocks(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys []uint32
		want string
	}{
		{name: "a role which does not exist", keys: nil, want: ""},
		{name: "a role without members", keys: []uint32{16390}, want: "SELECT pg_advisory_xact_lock(16390);"},
		{
			// The role (16390, first) is between its members, one of which is a member twice: from
			// PostgreSQL 16 a role can be granted to the same member by several grantors.
			name: "in ascending order, once each",
			keys: []uint32{16390, 16400, 16385, 16400, 16388},
			want: "SELECT pg_advisory_xact_lock(16385);SELECT pg_advisory_xact_lock(16388);" +
				"SELECT pg_advisory_xact_lock(16390);SELECT pg_advisory_xact_lock(16400);",
		},
		{
			// An OID is unsigned: its key is the one of oid::bigint, as with the previous versions
			// of the provider, which are excluded by the same locks.
			name: "highest OID",
			keys: []uint32{math.MaxUint32, 10},
			want: "SELECT pg_advisory_xact_lock(10);SELECT pg_advisory_xact_lock(4294967295);",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keys := slices.Clone(tc.keys)
			assert.Equal(t, tc.want, advisoryXactLocks(keys))
			assert.Equal(t, tc.keys, keys, "the keys are not modified")
		})
	}
}

// pgLockRole takes its locks in the ascending order of the OIDs, the one of the role among those
// of its members: while it waits for one of them, it holds all the lower ones and none of the
// higher ones.
func TestAccPgLockRoleOrder(t *testing.T) {
	skipIfNotAcc(t)

	dsn := testPostgresDSN(t)
	// The role is created between its members: its OID is between theirs.
	roles := testCreateLockRoles(t, "m1", "m2", "role", "m3")
	role := roles[2]
	dbExecute(t, dsn, fmt.Sprintf("GRANT %s TO %s, %s, %s", pq.QuoteIdentifier(role),
		pq.QuoteIdentifier(roles[0]), pq.QuoteIdentifier(roles[1]), pq.QuoteIdentifier(roles[3])))

	db := testOpenDB(t, dsn)
	var oids []uint32
	for _, r := range roles {
		oid, err := getRoleOID(db, r)
		if err != nil {
			t.Fatal(err)
		}
		oids = append(oids, oid)
	}
	if !slices.IsSorted(oids) {
		t.Fatalf("the OIDs of the roles %v are not in the order of their creation: %v", roles, oids)
	}

	// The role and its members, with the connected user when it created them (PostgreSQL 16+).
	keys := testRoleLockKeys(t, db, role)
	for _, oid := range oids {
		if !slices.Contains(keys, oid) {
			t.Fatalf("the OID %d is not one of those of role %s and of its members: %v", oid, role, keys)
		}
	}

	for i, key := range keys {
		func() {
			locker, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer deferredRollback(locker)
			var pid int
			if err := locker.QueryRow("SELECT pg_backend_pid()").Scan(&pid); err != nil {
				t.Fatal(err)
			}

			// Another transaction holds one of the locks
			holder, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer deferredRollback(holder)
			if _, err := holder.Exec("SELECT pg_advisory_xact_lock($1)", int64(key)); err != nil {
				t.Fatal(err)
			}

			locked := make(chan error, 1)
			go func() { locked <- pgLockRole(locker, role) }()

			held, waited := testWaitForAdvisoryLock(t, db, pid, locked)
			if !slices.Equal(held, keys[:i]) || waited != key {
				t.Errorf("the locks are %v: while the lock %d is held by another transaction, pgLockRole holds %v and waits for %d", keys, key, held, waited)
			}

			if err := holder.Rollback(); err != nil {
				t.Fatal(err)
			}
			if err := <-locked; err != nil {
				t.Fatal(err)
			}
			if held, _, _ := testAdvisoryLocks(t, db, pid); !slices.Equal(held, keys) {
				t.Errorf("pgLockRole holds the locks %v, instead of %v", held, keys)
			}
		}()
	}
}

// Transactions which lock at the same time roles which are members of one another, or which have
// members in common, are not aborted for a deadlock. The lock of the role was taken before those
// of its members, and those of the members in the order of the plan: a transaction took b, x then
// a while another one took a then x (members in the order of an index), or p, m1 then m2 while
// another one took q, m2 then m1 (in the order of the grants).
func TestAccPgLockRoleConcurrent(t *testing.T) {
	skipIfNotAcc(t)

	dsn := testPostgresDSN(t)
	// In the order of their OIDs
	roles := testCreateLockRoles(t, "x", "a", "b", "m1", "m2", "p", "q")
	x, a, b, m1, m2, p, q := roles[0], roles[1], roles[2], roles[3], roles[4], roles[5], roles[6]
	for _, grant := range [][2]string{
		// x is a member of a, a and x are members of b
		{a, x}, {b, a}, {b, x},
		// p and q have their members in common, granted in the other order
		{p, m1}, {p, m2}, {q, m2}, {q, m1},
		// b is a member of p
		{p, b},
	} {
		dbExecute(t, dsn, fmt.Sprintf("GRANT %s TO %s", pq.QuoteIdentifier(grant[0]), pq.QuoteIdentifier(grant[1])))
	}

	const workers, iterations = 8, 50
	db := testOpenDB(t, dsn)
	db.SetMaxOpenConns(workers)

	// The workers do not use t: they can still run after the test failed on the timeout. Each one
	// stops at its first error, which never waits for room in errs.
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			for i := range iterations {
				role := roles[rand.IntN(len(roles))]
				// As a grant, half of the times: the database is locked after the role.
				if err := testLockRoleOnce(db, role, i%2 == 0); err != nil {
					errs <- fmt.Errorf("worker %d, transaction %d, role %s: %w", w, i, role, err)
					return
				}
			}
		})
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Minute):
		t.Fatal("the transactions still wait for their locks after 5 minutes")
	}
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// testCreateLockRoles creates the roles one after the other, so that their OIDs are in this
// order, and drops them at the end of the test.
func testCreateLockRoles(t *testing.T, names ...string) []string {
	dsn := testPostgresDSN(t)
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	roles := make([]string, len(names))
	for i, name := range names {
		roles[i] = fmt.Sprintf("tf_tests_lock_%s_%s", name, suffix)
		dbExecute(t, dsn, "CREATE ROLE "+pq.QuoteIdentifier(roles[i]))
		t.Cleanup(func() { dbExecute(t, dsn, "DROP ROLE IF EXISTS "+pq.QuoteIdentifier(roles[i])) })
	}
	return roles
}

func testOpenDB(t *testing.T, dsn string) *sql.DB {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("could not create connection pool: %v", err)
	}
	t.Cleanup(func() { closeDB(t, db) })
	return db
}

// testRoleLockKeys returns the OIDs of the role and of its members, in ascending order.
func testRoleLockKeys(t *testing.T, db *sql.DB, role string) []uint32 {
	rows, err := db.Query(`
SELECT oid FROM pg_roles
WHERE rolname = $1
   OR oid IN (SELECT member FROM pg_auth_members WHERE roleid = (SELECT oid FROM pg_roles WHERE rolname = $1))
ORDER BY oid`, role)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var keys []uint32
	for rows.Next() {
		var key uint32
		if err := rows.Scan(&key); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return keys
}

// testAdvisoryLocks returns the keys of the advisory locks the backend holds, in ascending
// order, and the one it waits for, if it waits for one.
func testAdvisoryLocks(t *testing.T, db *sql.DB, pid int) (held []uint32, waited uint32, waiting bool) {
	// A bigint key is split in classid (its high half) and objid, objsubid is 1.
	rows, err := db.Query(`
SELECT objid, granted FROM pg_locks
WHERE locktype = 'advisory' AND classid = 0 AND objsubid = 1 AND pid = $1
ORDER BY objid`, pid)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var key uint32
		var granted bool
		if err := rows.Scan(&key, &granted); err != nil {
			t.Fatal(err)
		}
		if granted {
			held = append(held, key)
		} else {
			waited, waiting = key, true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return held, waited, waiting
}

// testWaitForAdvisoryLock waits until the backend waits for an advisory lock, and returns the
// locks it holds and the one it waits for. It fails when the locks are taken first (locked).
func testWaitForAdvisoryLock(t *testing.T, db *sql.DB, pid int, locked <-chan error) ([]uint32, uint32) {
	timeout := time.After(30 * time.Second)
	for {
		held, waited, waiting := testAdvisoryLocks(t, db, pid)
		if waiting {
			return held, waited
		}
		select {
		case err := <-locked:
			t.Fatalf("pgLockRole did not wait for the lock held by another transaction (error: %v)", err)
		case <-timeout:
			t.Fatalf("pgLockRole does not wait for a lock after 30 seconds, it holds %v", held)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// testLockRoleOnce locks the role, and the database if lockDatabase, in a transaction which
// holds the locks for a moment, as one of a resource.
func testLockRoleOnce(db *sql.DB, role string, lockDatabase bool) error {
	txn, err := db.Begin()
	if err != nil {
		return err
	}
	defer deferredRollback(txn)

	if err := pgLockRole(txn, role); err != nil {
		return err
	}
	if lockDatabase {
		if err := pgLockDatabase(txn, "postgres"); err != nil {
			return err
		}
	}
	time.Sleep(time.Duration(rand.IntN(2000)) * time.Microsecond)

	return txn.Commit()
}
