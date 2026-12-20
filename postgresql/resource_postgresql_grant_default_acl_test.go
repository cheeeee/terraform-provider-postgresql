package postgresql

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/blang/semver"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/lib/pq"
)

// The tests of this file are about the objects whose ACL is NULL: they have the default privileges of
// their type (acldefault), all of them for the owner and, for some types, privileges for PUBLIC.

func TestOwnedByRoleExpr(t *testing.T) {
	cases := []struct {
		grantedBy string
		want      string
	}{
		{"", "(pg_class.relowner = $1)"},
		{"o'wner", "(pg_class.relowner = $1 AND EXISTS (SELECT 1 FROM pg_roles WHERE oid = pg_class.relowner AND rolname = 'o''wner'))"},
	}
	for _, c := range cases {
		d := schema.TestResourceDataRaw(t, resourcePostgreSQLGrant().Schema, map[string]any{
			"database":    "db",
			"role":        "r",
			"schema":      "public",
			"object_type": "table",
			"privileges":  []any{"SELECT"},
			"granted_by":  c.grantedBy,
		})
		if got := ownedByRoleExpr(d, "pg_class.relowner", "$1"); got != c.want {
			t.Errorf("granted_by %q: got %q, want %q", c.grantedBy, got, c.want)
		}
	}
}

// TestGrantedPrivilegesMatch compares the privileges of an object with the ones of the resource: exactly for a
// role which does not own the object, and the privileges of the resource only (ALL standing for all the privileges
// of the object type, of the version) for its owner, but exactly for it too when the resource has no privileges.
func TestGrantedPrivilegesMatch(t *testing.T) {
	pg16 := &DBConnection{version: semver.MustParse("16.0.0")}
	pg17 := &DBConnection{version: semver.MustParse("17.0.0")}
	table16 := []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES", "TRIGGER"}
	table17 := append(append([]string{}, table16...), "MAINTAIN")

	cases := []struct {
		name       string
		db         *DBConnection
		objectType string
		privileges []string
		granted    []string
		owned      bool
		want       bool
	}{
		{"same", pg17, "table", []string{"SELECT"}, []string{"SELECT"}, false, true},
		{"more, not owner", pg17, "table", []string{"SELECT"}, []string{"SELECT", "INSERT"}, false, false},
		{"less, not owner", pg17, "table", []string{"SELECT", "INSERT"}, []string{"SELECT"}, false, false},
		{"ALL, not owner", pg17, "table", []string{"ALL"}, table17, false, true},
		{"more, owner", pg17, "table", []string{"SELECT"}, table17, true, true},
		{"less, owner", pg17, "table", []string{"SELECT", "INSERT"}, []string{"SELECT"}, true, false},
		// without privileges, the resource revokes all of them from the owner too: exact
		{"none wanted, owner", pg17, "table", []string{}, table17, true, false},
		{"none wanted, none granted, owner", pg17, "table", []string{}, []string{}, true, true},
		{"none wanted, database owner", pg17, "database", []string{}, []string{"CONNECT"}, true, false},
		{"none granted, owner", pg17, "table", []string{"SELECT"}, []string{}, true, false},
		{"ALL with MAINTAIN, owner", pg17, "table", []string{"ALL"}, table17, true, true},
		{"ALL without MAINTAIN on 17, owner", pg17, "table", []string{"ALL"}, table16, true, false},
		{"ALL on 16, owner", pg16, "table", []string{"ALL"}, table16, true, true},
		{"sequence ALL, owner", pg17, "sequence", []string{"ALL"}, []string{"USAGE", "SELECT", "UPDATE"}, true, true},
		{"sequence ALL without UPDATE, owner", pg17, "sequence", []string{"ALL"}, []string{"USAGE", "SELECT"}, true, false},
		{"database, owner", pg17, "database", []string{"CONNECT"}, []string{"CREATE", "CONNECT", "TEMPORARY"}, true, true},
	}
	for _, c := range cases {
		privileges := []any{}
		for _, p := range c.privileges {
			privileges = append(privileges, p)
		}
		d := schema.TestResourceDataRaw(t, resourcePostgreSQLGrant().Schema, map[string]any{
			"database":    "db",
			"role":        "r",
			"schema":      "public",
			"object_type": c.objectType,
			"privileges":  privileges,
		})
		granted := []any{}
		for _, p := range c.granted {
			granted = append(granted, p)
		}
		if got := grantedPrivilegesMatch(schema.NewSet(schema.HashString, granted), c.owned, c.db, d); got != c.want {
			t.Errorf("%s: got %t, want %t", c.name, got, c.want)
		}
	}
}

// testExecAsRole runs the statements, one after the other, in the database as the role (whose password is testRolePassword).
func testExecAsRole(t *testing.T, role, dbName string, statements ...string) {
	db := connectAsTestRole(t, role, dbName)
	defer closeDB(t, db)
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("could not execute %s as %s: %v", statement, role, err)
		}
	}
}

// testCheckQueryStrings checks the text array returned by the query, run in the database as the connected user, or
// as the role asRole (whose password is testRolePassword) when it is not empty.
func testCheckQueryStrings(t *testing.T, dbName, asRole, what, query string, want []string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		var db *sql.DB
		if asRole != "" {
			db = connectAsTestRole(t, asRole, dbName)
		} else {
			var err error
			config := getTestConfig(t)
			if db, err = sql.Open("postgres", config.connStr(dbName)); err != nil {
				return err
			}
		}
		defer closeDB(t, db)
		var got pq.StringArray
		if err := db.QueryRow(query).Scan(&got); err != nil {
			return fmt.Errorf("could not read %s: %w", what, err)
		}
		if !sameStrings(got, want) {
			return fmt.Errorf("%s: got %v, want %v", what, []string(got), want)
		}
		return nil
	}
}

// testTablePrivileges returns all the privileges of a table on the server, MAINTAIN from PostgreSQL 17.
func testTablePrivileges(t *testing.T) []string {
	privileges := []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES", "TRIGGER"}
	if testServerVersionNum(t) >= 170000 {
		privileges = append(privileges, "MAINTAIN")
	}
	return privileges
}

// testEffectivePrivilegesQuery returns the query of the privileges among `privileges` which the role holds on the
// object, according to the has_*_privilege function of PostgreSQL (e.g.: has_table_privilege), and not to the ACL.
func testEffectivePrivilegesQuery(function, role, object string, privileges []string) string {
	return fmt.Sprintf(`SELECT coalesce(array_agg(p), '{}') FROM unnest(%s::text[]) AS p WHERE %s(%s, %s, p)`,
		pq.QuoteLiteral("{"+strings.Join(privileges, ",")+"}"), function, pq.QuoteLiteral(role), pq.QuoteLiteral(object))
}

// TestAccPostgresqlGrantOwnedRelations grants privileges on tables and sequences to a role which owns some of them,
// like an application which creates its own tables (cyrilgdn/terraform-provider-postgresql#627, #303, #197), with ALL
// and with a part of the privileges, on all the objects of the schema and on a list of objects. The owner holds all
// the privileges of its objects by default, and keeps them after a GRANT or a REVOKE of only some privileges (the
// revoke of a list of objects): the plan is empty after the apply, and when the role creates a table or creates one
// again (its ACL is NULL), and the apply leaves the role all the privileges on it. A privilege of the resource which
// the role revokes from itself on one of its objects is seen, as one on a table of another owner which has no ACL.
func TestAccPostgresqlGrantOwnedRelations(t *testing.T) {
	skipIfNotAcc(t)

	tablePrivileges := testTablePrivileges(t)
	sequencePrivileges := []string{"USAGE", "SELECT", "UPDATE"}

	table := func(name string) string { return name }
	sequence := func(name string) string { return name + "_id_seq" }

	cases := []struct {
		name       string
		objectType string
		// the name of the object of a table: the table itself, or the sequence of its column id
		object     func(string) string
		allObjects bool
		privileges []string
		// the privileges of the role in the ACL of each object after the apply, and all of them
		acl, all []string
	}{
		{"table_all_in_schema_all", "table", table, true, []string{"ALL"}, tablePrivileges, tablePrivileges},
		{"table_all_in_schema_some", "table", table, true, []string{"SELECT", "INSERT", "UPDATE", "DELETE"}, []string{"SELECT", "INSERT", "UPDATE", "DELETE"}, tablePrivileges},
		{"table_objects_all", "table", table, false, []string{"ALL"}, tablePrivileges, tablePrivileges},
		{"table_objects_some", "table", table, false, []string{"SELECT", "INSERT", "UPDATE", "DELETE"}, []string{"SELECT", "INSERT", "UPDATE", "DELETE"}, tablePrivileges},
		{"sequence_all_in_schema_all", "sequence", sequence, true, []string{"ALL"}, sequencePrivileges, sequencePrivileges},
		{"sequence_all_in_schema_some", "sequence", sequence, true, []string{"USAGE", "SELECT"}, []string{"USAGE", "SELECT"}, sequencePrivileges},
		{"sequence_objects_all", "sequence", sequence, false, []string{"ALL"}, sequencePrivileges, sequencePrivileges},
		{"sequence_objects_some", "sequence", sequence, false, []string{"USAGE"}, []string{"USAGE"}, sequencePrivileges},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dbSuffix, teardown := setupTestDatabase(t, true, true)
			defer teardown()
			dbName, roleName := getTestDBNames(dbSuffix)

			// own1 and own2 (and their sequences) belong to the role, other to the connected user
			dbConfig := getTestConfig(t)
			dsn := dbConfig.connStr(dbName)
			dbExecute(t, dsn, fmt.Sprintf("GRANT CREATE ON SCHEMA test_schema TO %s", roleName))
			testExecAsRole(t, roleName, dbName,
				"CREATE TABLE test_schema.own1 (id serial PRIMARY KEY, val text)",
				"CREATE TABLE test_schema.own2 (id serial PRIMARY KEY, val text)",
			)
			dbExecute(t, dsn, "CREATE TABLE test_schema.other (id serial PRIMARY KEY, val text)")

			objects := "[]"
			// REVOKE ALL ON ALL TABLES IN SCHEMA takes all the privileges from the owner too, the revoke of a
			// list of objects only the ones of the resource
			ownACL := c.acl
			if !c.allObjects {
				objects = hclStringList([]string{c.object("own1"), c.object("own2"), c.object("other")})
				ownACL = c.all
			}
			config := fmt.Sprintf(`
resource "postgresql_grant" "test" {
  database    = %q
  role        = %q
  schema      = "test_schema"
  object_type = %q
  objects     = %s
  privileges  = %s
}
`, dbName, roleName, c.objectType, objects, hclStringList(c.privileges))

			aclOf := func(name string, want []string) resource.TestCheckFunc {
				return testCheckQueryStrings(t, dbName, "", "the ACL of "+name, fmt.Sprintf(`
SELECT coalesce(array_agg(p.privilege_type), '{}')
FROM pg_class c, aclexplode(c.relacl) p
WHERE c.oid = %s::regclass AND p.grantee = %s::regrole`, pq.QuoteLiteral("test_schema."+name), pq.QuoteLiteral(roleName)), want)
			}
			holds := func(name string, privileges []string) resource.TestCheckFunc {
				return testCheckQueryStrings(t, dbName, "", "the privileges of the role on "+name, testEffectivePrivilegesQuery(
					"has_"+c.objectType+"_privilege", roleName, "test_schema."+name, privileges), privileges)
			}
			// an object of the role which nobody changed: no ACL, and all the privileges of the owner
			untouched := func(name string) resource.TestCheckFunc {
				return resource.ComposeTestCheckFunc(
					testCheckQueryStrings(t, dbName, "", "the ACL of "+name, fmt.Sprintf(
						"SELECT ARRAY[coalesce(relacl::text, 'NULL')] FROM pg_class WHERE oid = %s::regclass", pq.QuoteLiteral("test_schema."+name)),
						[]string{"NULL"}),
					holds(name, c.all),
				)
			}

			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testCheckCompatibleVersion(t, featurePrivileges)
				},
				Providers: testAccProviders,
				Steps: []resource.TestStep{
					{
						// the plan which follows the apply is empty
						Config: config,
						Check: resource.ComposeTestCheckFunc(
							aclOf(c.object("own1"), ownACL), aclOf(c.object("own2"), ownACL), aclOf(c.object("other"), c.acl),
						),
					},
					{
						// the role creates a new table (and its sequence), and one of its tables again: they have no ACL
						PreConfig: func() {
							testExecAsRole(t, roleName, dbName,
								"CREATE TABLE test_schema.own3 (id serial PRIMARY KEY, val text)",
								"DROP TABLE test_schema.own1",
								"CREATE TABLE test_schema.own1 (id serial PRIMARY KEY, val text)",
							)
						},
						Config:   config,
						PlanOnly: true,
					},
					{
						Config: config,
						Check: resource.ComposeTestCheckFunc(
							untouched(c.object("own1")), untouched(c.object("own3")),
							aclOf(c.object("own2"), ownACL), aclOf(c.object("other"), c.acl),
						),
					},
					{
						// the role revokes from itself a privilege of the resource on one of its objects: the
						// apply grants it again (one refresh only: see TestAccPostgresqlGrantFunctionSignatureMixed)
						PreConfig: func() {
							testExecAsRole(t, roleName, dbName, fmt.Sprintf("REVOKE %s ON %s test_schema.%s FROM %s",
								c.acl[0], strings.ToUpper(c.objectType), pq.QuoteIdentifier(c.object("own2")), pq.QuoteIdentifier(roleName)))
						},
						Config: config,
						Check:  resource.ComposeTestCheckFunc(holds(c.object("own2"), c.acl), aclOf(c.object("other"), c.acl)),
					},
					{
						// a table of another owner which has no ACL: the role has no privilege on it
						PreConfig: func() {
							dbExecute(t, dsn, "DROP TABLE test_schema.other")
							dbExecute(t, dsn, "CREATE TABLE test_schema.other (id serial PRIMARY KEY, val text)")
						},
						Config: config,
						Check:  resource.ComposeTestCheckFunc(aclOf(c.object("other"), c.acl), holds(c.object("own2"), c.acl)),
					},
				},
			})
		})
	}
}

// TestAccPostgresqlGrantPublicDefaultPrivileges revokes (or grants) privileges which PUBLIC holds by default, then
// the object gets the default privileges back outside of Terraform (cyrilgdn/terraform-provider-postgresql#186): it
// is created again, or a new object is created in the schema, and its ACL is NULL. PUBLIC has then CONNECT and
// TEMPORARY on a database, EXECUTE on a function, USAGE on a type and on a language, and nothing on a schema: the
// plan restores what the resource says, and does not change what is already right. The privileges of PUBLIC are
// checked with the has_*_privilege functions for a role which has no other privilege on the objects.
func TestAccPostgresqlGrantPublicDefaultPrivileges(t *testing.T) {
	skipIfNotAcc(t)

	const function = "CREATE FUNCTION test_schema.f() RETURNS int LANGUAGE sql AS 'SELECT 1'"
	const functionArg = "CREATE FUNCTION test_schema.f(integer) RETURNS int LANGUAGE sql AS 'SELECT 1'"
	const typ = "CREATE TYPE test_schema.ty AS ENUM ('a')"
	databasePrivileges := []string{"CONNECT", "TEMPORARY", "CREATE"}

	cases := []struct {
		name       string
		objectType string
		schema     string
		objects    []string
		privileges []string
		superuser  bool
		setup      []string
		// the statements which give the object its default privileges back, in the database postgres when inDB is false
		reset []string
		inDB  bool
		// has_*_privilege function, the object which it checks (first before the reset, when it is another one),
		// the privileges which it checks, and the ones of PUBLIC
		check, object, first string
		checked, after       []string
		drift                bool
	}{
		{
			name: "database_revoked", objectType: "database", privileges: []string{},
			reset: []string{"DROP DATABASE {db}", "CREATE DATABASE {db}"}, inDB: false,
			check: "has_database_privilege", object: "{db}", checked: databasePrivileges, after: []string{}, drift: true,
		},
		{
			name: "database_default", objectType: "database", privileges: []string{"CONNECT", "TEMPORARY"},
			reset: []string{"DROP DATABASE {db}", "CREATE DATABASE {db}"}, inDB: false,
			check: "has_database_privilege", object: "{db}", checked: databasePrivileges, after: []string{"CONNECT", "TEMPORARY"},
		},
		{
			name: "function_revoked", objectType: "function", schema: "test_schema", objects: []string{"f"}, privileges: []string{},
			setup: []string{function}, reset: []string{"DROP FUNCTION test_schema.f()", function}, inDB: true,
			check: "has_function_privilege", object: "test_schema.f()", checked: []string{"EXECUTE"}, after: []string{}, drift: true,
		},
		{
			name: "function_default", objectType: "function", schema: "test_schema", objects: []string{"f"}, privileges: []string{"EXECUTE"},
			setup: []string{function}, reset: []string{"DROP FUNCTION test_schema.f()", function}, inDB: true,
			check: "has_function_privilege", object: "test_schema.f()", checked: []string{"EXECUTE"}, after: []string{"EXECUTE"},
		},
		{
			// a new function of the schema has the default privileges
			name: "function_all_in_schema_revoked", objectType: "function", schema: "test_schema", objects: []string{}, privileges: []string{},
			setup: []string{function}, reset: []string{"CREATE FUNCTION test_schema.g() RETURNS int LANGUAGE sql AS 'SELECT 1'"}, inDB: true,
			check: "has_function_privilege", first: "test_schema.f()", object: "test_schema.g()", checked: []string{"EXECUTE"}, after: []string{}, drift: true,
		},
		{
			name: "function_signature_revoked", objectType: "function", schema: "test_schema", objects: []string{"f(integer)"}, privileges: []string{},
			setup: []string{functionArg}, reset: []string{"DROP FUNCTION test_schema.f(integer)", functionArg}, inDB: true,
			check: "has_function_privilege", object: "test_schema.f(integer)", checked: []string{"EXECUTE"}, after: []string{}, drift: true,
		},
		{
			name: "function_signature_default", objectType: "function", schema: "test_schema", objects: []string{"f(integer)"}, privileges: []string{"EXECUTE"},
			setup: []string{functionArg}, reset: []string{"DROP FUNCTION test_schema.f(integer)", functionArg}, inDB: true,
			check: "has_function_privilege", object: "test_schema.f(integer)", checked: []string{"EXECUTE"}, after: []string{"EXECUTE"},
		},
		{
			name: "type_revoked", objectType: "type", schema: "test_schema", objects: []string{"ty"}, privileges: []string{},
			setup: []string{typ}, reset: []string{"DROP TYPE test_schema.ty", typ}, inDB: true,
			check: "has_type_privilege", object: "test_schema.ty", checked: []string{"USAGE"}, after: []string{}, drift: true,
		},
		{
			name: "type_default", objectType: "type", schema: "test_schema", objects: []string{"ty"}, privileges: []string{"USAGE"},
			setup: []string{typ}, reset: []string{"DROP TYPE test_schema.ty", typ}, inDB: true,
			check: "has_type_privilege", object: "test_schema.ty", checked: []string{"USAGE"}, after: []string{"USAGE"},
		},
		{
			// the languages belong to the superuser: the ACL is set back to NULL in the catalog
			name: "language_revoked", objectType: "language", objects: []string{"plpgsql"}, privileges: []string{}, superuser: true,
			reset: []string{"UPDATE pg_catalog.pg_language SET lanacl = NULL WHERE lanname = 'plpgsql'"}, inDB: true,
			check: "has_language_privilege", object: "plpgsql", checked: []string{"USAGE"}, after: []string{}, drift: true,
		},
		{
			// PUBLIC has no privilege on a schema by default
			name: "schema_revoked", objectType: "schema", schema: "test_public_schema", privileges: []string{},
			setup: []string{"CREATE SCHEMA test_public_schema", "GRANT USAGE ON SCHEMA test_public_schema TO PUBLIC"},
			reset: []string{"DROP SCHEMA test_public_schema", "CREATE SCHEMA test_public_schema"}, inDB: true,
			check: "has_schema_privilege", object: "test_public_schema", checked: []string{"USAGE", "CREATE"}, after: []string{},
		},
		{
			name: "schema_usage", objectType: "schema", schema: "test_public_schema", privileges: []string{"USAGE"},
			setup: []string{"CREATE SCHEMA test_public_schema"},
			reset: []string{"DROP SCHEMA test_public_schema", "CREATE SCHEMA test_public_schema"}, inDB: true,
			check: "has_schema_privilege", object: "test_public_schema", checked: []string{"USAGE", "CREATE"}, after: []string{"USAGE"}, drift: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.superuser {
				skipIfNotSuperuser(t)
			}
			dbSuffix, teardown := setupTestDatabase(t, true, true)
			defer teardown()
			dbName, roleName := getTestDBNames(dbSuffix)
			config := getTestConfig(t)
			for _, statement := range c.setup {
				dbExecute(t, config.connStr(dbName), statement)
			}

			optional := ""
			if c.schema != "" {
				optional += fmt.Sprintf("  schema      = %q\n", c.schema)
			}
			if c.objects != nil {
				optional += fmt.Sprintf("  objects     = %s\n", hclStringList(c.objects))
			}
			tfConfig := fmt.Sprintf(`
resource "postgresql_grant" "test" {
  database    = %q
  role        = "public"
  object_type = %q
%s  privileges  = %s
}
`, dbName, c.objectType, optional, hclStringList(c.privileges))

			// roleName has no privilege on the objects but the ones of PUBLIC
			publicPrivileges := func(object string) resource.TestCheckFunc {
				return testCheckQueryStrings(t, dbName, "", "the privileges of PUBLIC on "+object,
					testEffectivePrivilegesQuery(c.check, roleName, strings.ReplaceAll(object, "{db}", dbName), c.checked), c.after)
			}
			first := c.first
			if first == "" {
				first = c.object
			}

			after := resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("postgresql_grant.test", "privileges.#", fmt.Sprint(len(c.privileges))),
				publicPrivileges(first), publicPrivileges(c.object),
			)
			reset := resource.TestStep{
				PreConfig: func() {
					dsn := config.connStr("postgres")
					if c.inDB {
						dsn = config.connStr(dbName)
					}
					for _, statement := range c.reset {
						dbExecute(t, dsn, strings.ReplaceAll(statement, "{db}", pq.QuoteIdentifier(dbName)))
					}
				},
				Config:             tfConfig,
				PlanOnly:           true,
				ExpectNonEmptyPlan: c.drift,
			}
			if c.drift && len(c.objects) == 0 && c.objects != nil {
				// several functions: the change is seen by one refresh only, and the apply revokes again
				// (see TestAccPostgresqlGrantFunctionSignatureMixed)
				reset.PlanOnly, reset.ExpectNonEmptyPlan, reset.Check = false, false, after
			}

			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testCheckCompatibleVersion(t, featurePrivileges)
				},
				Providers: testAccProviders,
				Steps: []resource.TestStep{
					{
						Config: tfConfig,
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr("postgresql_grant.test", "privileges.#", fmt.Sprint(len(c.privileges))),
							publicPrivileges(first),
						),
					},
					reset,
					{
						Config: tfConfig,
						Check:  after,
					},
				},
			})
		})
	}
}

// TestAccPostgresqlGrantOwnerDefaultPrivileges grants ALL to the owner of an object of every other object type, then
// the object gets its default privileges back outside of Terraform: its ACL is NULL. The owner holds then all the
// privileges of the object (acldefault) and the plan is empty. The objects of the role are created again by the
// role itself; the objects which only a superuser can create get back their NULL ACL in the catalog.
func TestAccPostgresqlGrantOwnerDefaultPrivileges(t *testing.T) {
	skipIfNotAcc(t)

	const fn = "CREATE FUNCTION test_owned.f(a integer) RETURNS int LANGUAGE sql AS 'SELECT 1'"
	cases := []struct {
		name       string
		objectType string
		schema     string
		objects    []string
		// superuser: the setup and the reset are run as the connected user, who must be a superuser,
		// and the grant is for currentUser when it is true
		superuser, currentUser bool
		setup, reset           []string
		check, object          string
		all                    []string
	}{
		{
			name: "database", objectType: "database", superuser: true,
			setup: []string{"ALTER DATABASE {db} OWNER TO {role}"},
			reset: []string{"UPDATE pg_catalog.pg_database SET datacl = NULL WHERE datname = current_database()"},
			check: "has_database_privilege", object: "{db}", all: []string{"CREATE", "CONNECT", "TEMPORARY"},
		},
		{
			name: "schema", objectType: "schema", schema: "test_owned",
			setup: []string{"CREATE SCHEMA test_owned"},
			reset: []string{"DROP SCHEMA test_owned", "CREATE SCHEMA test_owned"},
			check: "has_schema_privilege", object: "test_owned", all: []string{"CREATE", "USAGE"},
		},
		{
			name: "function", objectType: "function", schema: "test_owned", objects: []string{"f"},
			setup: []string{"CREATE SCHEMA test_owned", fn},
			reset: []string{"DROP FUNCTION test_owned.f(integer)", fn},
			check: "has_function_privilege", object: "test_owned.f(integer)", all: []string{"EXECUTE"},
		},
		{
			name: "function_signature", objectType: "function", schema: "test_owned", objects: []string{"f(integer)"},
			setup: []string{"CREATE SCHEMA test_owned", fn},
			reset: []string{"DROP FUNCTION test_owned.f(integer)", fn},
			check: "has_function_privilege", object: "test_owned.f(integer)", all: []string{"EXECUTE"},
		},
		{
			name: "type", objectType: "type", schema: "test_owned", objects: []string{"ty"},
			setup: []string{"CREATE SCHEMA test_owned", "CREATE TYPE test_owned.ty AS ENUM ('a')"},
			reset: []string{"DROP TYPE test_owned.ty", "CREATE TYPE test_owned.ty AS ENUM ('a')"},
			check: "has_type_privilege", object: "test_owned.ty", all: []string{"USAGE"},
		},
		{
			name: "domain", objectType: "domain", schema: "test_owned", objects: []string{"dom"},
			setup: []string{"CREATE SCHEMA test_owned", "CREATE DOMAIN test_owned.dom AS integer"},
			reset: []string{"DROP DOMAIN test_owned.dom", "CREATE DOMAIN test_owned.dom AS integer"},
			check: "has_type_privilege", object: "test_owned.dom", all: []string{"USAGE"},
		},
		{
			name: "large_object", objectType: "large_object", objects: []string{"9101"},
			setup: []string{"SELECT lo_create(9101)"},
			reset: []string{"SELECT lo_unlink(9101)", "SELECT lo_create(9101)"},
			check: "has_largeobject_privilege", object: "9101", all: []string{"SELECT", "UPDATE"},
		},
		{
			name: "foreign_server", objectType: "foreign_server", objects: []string{"test_owned_srv"}, superuser: true,
			setup: []string{
				"CREATE FOREIGN DATA WRAPPER test_owned_fdw",
				"GRANT USAGE ON FOREIGN DATA WRAPPER test_owned_fdw TO {role}",
				"CREATE SERVER test_owned_srv FOREIGN DATA WRAPPER test_owned_fdw",
				"ALTER SERVER test_owned_srv OWNER TO {role}",
			},
			reset: []string{"UPDATE pg_catalog.pg_foreign_server SET srvacl = NULL WHERE srvname = 'test_owned_srv'"},
			check: "has_server_privilege", object: "test_owned_srv", all: []string{"USAGE"},
		},
		{
			// the owner of a foreign data wrapper is a superuser
			name: "foreign_data_wrapper", objectType: "foreign_data_wrapper", objects: []string{"test_owned_fdw"}, superuser: true, currentUser: true,
			setup: []string{"CREATE FOREIGN DATA WRAPPER test_owned_fdw"},
			reset: []string{"UPDATE pg_catalog.pg_foreign_data_wrapper SET fdwacl = NULL WHERE fdwname = 'test_owned_fdw'"},
		},
		{
			// the languages belong to the superuser
			name: "language", objectType: "language", objects: []string{"plpgsql"}, superuser: true, currentUser: true,
			reset: []string{"UPDATE pg_catalog.pg_language SET lanacl = NULL WHERE lanname = 'plpgsql'"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.superuser {
				skipIfNotSuperuser(t)
			}
			dbSuffix, teardown := setupTestDatabase(t, true, true)
			defer teardown()
			dbName, roleName := getTestDBNames(dbSuffix)
			config := getTestConfig(t)
			grantee := roleName
			if c.currentUser {
				grantee = config.Username
			}

			// the role creates its objects itself; the superuser objects are created by the connected user
			run := func(statements []string) {
				for _, statement := range statements {
					statement = strings.NewReplacer("{db}", pq.QuoteIdentifier(dbName), "{role}", pq.QuoteIdentifier(roleName)).Replace(statement)
					if c.superuser {
						dbExecute(t, config.connStr(dbName), statement)
					} else {
						testExecAsRole(t, roleName, dbName, statement)
					}
				}
			}
			dbExecute(t, config.connStr(dbName), fmt.Sprintf("GRANT CREATE ON DATABASE %s TO %s", pq.QuoteIdentifier(dbName), roleName))
			run(c.setup)

			optional := ""
			if c.schema != "" {
				optional += fmt.Sprintf("  schema      = %q\n", c.schema)
			}
			if c.objects != nil {
				optional += fmt.Sprintf("  objects     = %s\n", hclStringList(c.objects))
			}
			tfConfig := fmt.Sprintf(`
resource "postgresql_grant" "test" {
  database    = %q
  role        = %q
  object_type = %q
%s  privileges  = ["ALL"]
}
`, dbName, grantee, c.objectType, optional)

			checks := []resource.TestCheckFunc{resource.TestCheckResourceAttr("postgresql_grant.test", "privileges.#", "1")}
			if c.check != "" && c.check != "has_largeobject_privilege" {
				// the role is not always visible to the connected user when it is not a superuser
				asRole := roleName
				if c.superuser {
					asRole = ""
				}
				checks = append(checks, testCheckQueryStrings(t, dbName, asRole, "the privileges of the owner",
					testEffectivePrivilegesQuery(c.check, grantee, strings.ReplaceAll(c.object, "{db}", dbName), c.all), c.all))
			}

			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testCheckCompatibleVersion(t, featurePrivileges)
				},
				Providers: testAccProviders,
				Steps: []resource.TestStep{
					{
						Config: tfConfig,
						Check:  resource.ComposeTestCheckFunc(checks...),
					},
					{
						PreConfig: func() { run(c.reset) },
						Config:    tfConfig,
						PlanOnly:  true,
					},
					{
						Config: tfConfig,
						Check:  resource.ComposeTestCheckFunc(checks...),
					},
				},
			})
		})
	}
}

// TestAccPostgresqlGrantPublicDefaultPrivilegesRoutineKinds revokes the default EXECUTE of PUBLIC on all the
// functions, all the procedures or all the routines of a schema which has functions and procedures. The revoke ON
// ALL FUNCTIONS IN SCHEMA does not change the procedures, nor ON ALL PROCEDURES the functions: the routines of the
// other kind keep their default privileges and are not a change, even a new one, whereas a new routine of the kind
// of the resource is one, and the apply revokes its privileges.
func TestAccPostgresqlGrantPublicDefaultPrivilegesRoutineKinds(t *testing.T) {
	skipIfNotAcc(t)

	// the names of the functions begin with f, the ones of the procedures with p
	create := func(name string) string {
		if strings.HasPrefix(name, "p") {
			return fmt.Sprintf("CREATE PROCEDURE test_schema.%s() LANGUAGE sql AS 'SELECT 1'", name)
		}
		return fmt.Sprintf("CREATE FUNCTION test_schema.%s() RETURNS int LANGUAGE sql AS 'SELECT 1'", name)
	}
	cases := []struct {
		objectType string
		// the prefixes of the names of the routines which the resource manages
		managed string
	}{
		{"function", "f"},
		{"procedure", "p"},
		{"routine", "fp"},
	}

	for _, c := range cases {
		t.Run(c.objectType, func(t *testing.T) {
			dbSuffix, teardown := setupTestDatabase(t, true, true)
			defer teardown()
			dbName, roleName := getTestDBNames(dbSuffix)
			config := getTestConfig(t)
			for _, name := range []string{"f1", "p1"} {
				dbExecute(t, config.connStr(dbName), create(name))
			}

			tfConfig := fmt.Sprintf(`
resource "postgresql_grant" "test" {
  database    = %q
  role        = "public"
  schema      = "test_schema"
  object_type = %q
  objects     = []
  privileges  = []
}
`, dbName, c.objectType)

			// roleName has no privilege on the routines but the ones of PUBLIC
			publicExecute := func(names ...string) resource.TestCheckFunc {
				checks := []resource.TestCheckFunc{}
				for _, name := range names {
					want := []string{"EXECUTE"}
					if strings.Contains(c.managed, name[:1]) {
						want = []string{}
					}
					checks = append(checks, testCheckQueryStrings(t, dbName, "", "the privileges of PUBLIC on "+name, testEffectivePrivilegesQuery(
						"has_function_privilege", roleName, "test_schema."+name+"()", []string{"EXECUTE"}), want))
				}
				return resource.ComposeTestCheckFunc(checks...)
			}
			createRoutines := func(names ...string) func() {
				return func() {
					for _, name := range names {
						dbExecute(t, config.connStr(dbName), create(name))
					}
				}
			}

			steps := []resource.TestStep{
				{
					// the plan which follows the apply is empty
					Config: tfConfig,
					Check:  publicExecute("f1", "p1"),
				},
			}
			newManaged := []string{}
			for _, name := range []string{"f2", "p2"} {
				if strings.Contains(c.managed, name[:1]) {
					newManaged = append(newManaged, name)
				} else {
					// a new routine of the other kind: no change
					steps = append(steps, resource.TestStep{PreConfig: createRoutines(name), Config: tfConfig, PlanOnly: true})
				}
			}
			steps = append(steps, resource.TestStep{
				// a new routine of the kind of the resource: the apply revokes its privileges (one refresh only:
				// see TestAccPostgresqlGrantFunctionSignatureMixed)
				PreConfig: createRoutines(newManaged...),
				Config:    tfConfig,
				Check:     publicExecute("f1", "p1", "f2", "p2"),
			})

			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testCheckCompatibleVersion(t, featurePrivileges)
					testCheckCompatibleVersion(t, featureProcedure)
				},
				Providers: testAccProviders,
				Steps:     steps,
			})
		})
	}
}

// TestAccPostgresqlGrantOwnedRelationsNoPrivileges revokes all the privileges of a role on its own table
// (privileges = []), on a list of objects and on all the tables of the schema. The owner holds all of them by
// default, and gets none after the apply: a privilege which it grants to itself again, or which it holds on its table
// created again (its ACL is NULL), is a change, and the apply revokes it.
func TestAccPostgresqlGrantOwnedRelationsNoPrivileges(t *testing.T) {
	skipIfNotAcc(t)

	for _, allObjects := range []bool{false, true} {
		name := "objects"
		if allObjects {
			name = "all_in_schema"
		}
		t.Run(name, func(t *testing.T) {
			dbSuffix, teardown := setupTestDatabase(t, true, true)
			defer teardown()
			dbName, roleName := getTestDBNames(dbSuffix)
			dbConfig := getTestConfig(t)
			dbExecute(t, dbConfig.connStr(dbName), fmt.Sprintf("GRANT CREATE ON SCHEMA test_schema TO %s", roleName))
			testExecAsRole(t, roleName, dbName, "CREATE TABLE test_schema.own1 (id int)")

			objects := `["own1"]`
			if allObjects {
				objects = "[]"
			}
			config := fmt.Sprintf(`
resource "postgresql_grant" "test" {
  database    = %q
  role        = %q
  schema      = "test_schema"
  object_type = "table"
  objects     = %s
  privileges  = []
}
`, dbName, roleName, objects)

			// the role has no privilege on its table: none in the ACL, nor for PostgreSQL
			none := resource.ComposeTestCheckFunc(
				testCheckQueryStrings(t, dbName, "", "the ACL of own1", fmt.Sprintf(`
SELECT coalesce(array_agg(p.privilege_type), '{}')
FROM pg_class c, aclexplode(c.relacl) p
WHERE c.oid = 'test_schema.own1'::regclass AND p.grantee = %s::regrole`, pq.QuoteLiteral(roleName)), []string{}),
				testCheckQueryStrings(t, dbName, "", "the privileges of the role on own1", testEffectivePrivilegesQuery(
					"has_table_privilege", roleName, "test_schema.own1", testTablePrivileges(t)), []string{}),
			)
			// a change outside of Terraform: seen by the plan of a list of objects, and by the apply of all the
			// tables of the schema (one refresh only: see TestAccPostgresqlGrantFunctionSignatureMixed)
			changed := func(statements ...string) []resource.TestStep {
				preConfig := func() { testExecAsRole(t, roleName, dbName, statements...) }
				if allObjects {
					return []resource.TestStep{{PreConfig: preConfig, Config: config, Check: none}}
				}
				return []resource.TestStep{
					{PreConfig: preConfig, Config: config, PlanOnly: true, ExpectNonEmptyPlan: true},
					{Config: config, Check: none},
				}
			}

			steps := []resource.TestStep{{Config: config, Check: none}}
			steps = append(steps, changed(fmt.Sprintf("GRANT SELECT ON test_schema.own1 TO %s", pq.QuoteIdentifier(roleName)))...)
			steps = append(steps, changed("DROP TABLE test_schema.own1", "CREATE TABLE test_schema.own1 (id int)")...)

			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testCheckCompatibleVersion(t, featurePrivileges)
				},
				Providers: testAccProviders,
				Steps:     steps,
			})
		})
	}
}

// TestAccPostgresqlGrantGrantedByToOwner grants SELECT to the owner of a table (test_gb_owner) with granted_by, on
// PostgreSQL 19. Granted by the owner itself: the default privileges of the owner are granted by it, so the owner has
// to hold SELECT and its other privileges are not a change, even on its table created again (a NULL ACL); the apply
// which follows a change revokes the privileges which were read, the other ones of the owner too. Granted by another
// role: only the privileges granted by this role are read, exactly, and not the ones of the owner.
func TestAccPostgresqlGrantGrantedByToOwner(t *testing.T) {
	skipIfNotAcc(t)

	config := func(grantedBy string) string {
		return fmt.Sprintf(`
resource "postgresql_grant" "test" {
  database    = "postgres"
  role        = "test_gb_owner"
  schema      = "test_gb_schema"
  object_type = "table"
  objects     = ["t"]
  privileges  = ["SELECT"]
  granted_by  = %q
}
`, grantedBy)
	}
	// as runs the statements as the role, which the connected user joins for the time of the statements
	as := func(t *testing.T, role string, statements ...string) func() {
		return func() {
			dsn := testPostgresDSN(t)
			dbExecute(t, dsn, "GRANT "+role+" TO CURRENT_USER")
			dbExecute(t, dsn, "SET ROLE "+role+"; "+strings.Join(statements, "; ")+"; RESET ROLE")
			dbExecute(t, dsn, "REVOKE "+role+" FROM CURRENT_USER")
		}
	}
	// ownerACL checks the privileges which the grantor granted to the owner on the table
	ownerACL := func(t *testing.T, grantor string, want []string) resource.TestCheckFunc {
		return testCheckGrantors(t, fmt.Sprintf(`SELECT coalesce(array_agg(p.privilege_type), '{}')
FROM pg_class c, aclexplode(c.relacl) p
WHERE c.oid = 'test_gb_schema.t'::regclass AND p.grantee = 'test_gb_owner'::regrole AND p.grantor = %s::regrole`,
			pq.QuoteLiteral(grantor)), want)
	}

	t.Run("owner", func(t *testing.T) {
		resource.Test(t, resource.TestCase{
			PreCheck: func() {
				testAccPreCheck(t)
				testSkipUnlessGrantedBy(t)
				t.Cleanup(testSetupGrantedBy(t))
			},
			Providers: testAccProviders,
			Steps: []resource.TestStep{
				{
					// the revoke and the grant of SELECT leave the other privileges of the owner in place
					Config: config("test_gb_owner"),
					Check:  ownerACL(t, "test_gb_owner", testTablePrivileges(t)),
				},
				{
					PreConfig:          as(t, "test_gb_owner", "REVOKE SELECT ON test_gb_schema.t FROM test_gb_owner"),
					Config:             config("test_gb_owner"),
					PlanOnly:           true,
					ExpectNonEmptyPlan: true,
				},
				{
					// the update revokes the privileges which were read before it grants SELECT
					Config: config("test_gb_owner"),
					Check:  ownerACL(t, "test_gb_owner", []string{"SELECT"}),
				},
				{
					PreConfig: as(t, "test_gb_owner", "DROP TABLE test_gb_schema.t", "CREATE TABLE test_gb_schema.t (a int)"),
					Config:    config("test_gb_owner"),
					PlanOnly:  true,
				},
			},
		})
	})

	t.Run("other_role", func(t *testing.T) {
		skipIfNotSuperuser(t)
		resource.Test(t, resource.TestCase{
			PreCheck: func() {
				testAccPreCheck(t)
				testSkipUnlessGrantedBy(t)
				t.Cleanup(testSetupGrantedBy(t))
				dbExecute(t, testPostgresDSN(t), "GRANT SELECT ON test_gb_schema.t TO test_gb_grantor WITH GRANT OPTION")
			},
			Providers: testAccProviders,
			Steps: []resource.TestStep{
				{
					Config: config("test_gb_grantor"),
					Check:  ownerACL(t, "test_gb_grantor", []string{"SELECT"}),
				},
				{
					// the privileges of the owner, granted by itself, are not the ones of the resource: no change
					PreConfig: as(t, "test_gb_owner", "REVOKE SELECT ON test_gb_schema.t FROM test_gb_owner"),
					Config:    config("test_gb_grantor"),
					PlanOnly:  true,
				},
				{
					PreConfig: func() {
						dbExecute(t, testPostgresDSN(t), "REVOKE SELECT ON test_gb_schema.t FROM test_gb_owner GRANTED BY test_gb_grantor")
					},
					Config:             config("test_gb_grantor"),
					PlanOnly:           true,
					ExpectNonEmptyPlan: true,
				},
				{
					Config: config("test_gb_grantor"),
					Check:  ownerACL(t, "test_gb_grantor", []string{"SELECT"}),
				},
			},
		})
	})
}
