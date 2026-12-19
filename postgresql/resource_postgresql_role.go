package postgresql

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/customdiff"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	"github.com/lib/pq"
)

const (
	roleBypassRLSAttr                       = "bypass_row_level_security"
	roleConnLimitAttr                       = "connection_limit"
	roleCreateDBAttr                        = "create_database"
	roleCreateRoleAttr                      = "create_role"
	roleEncryptedPassAttr                   = "encrypted_password"
	roleIdleInTransactionSessionTimeoutAttr = "idle_in_transaction_session_timeout"
	roleInheritAttr                         = "inherit"
	roleLoginAttr                           = "login"
	roleNameAttr                            = "name"
	rolePasswordAttr                        = "password"
	rolePasswordWOAttr                      = "password_wo"
	rolePasswordWOVersionAttr               = "password_wo_version"
	roleReplicationAttr                     = "replication"
	roleSkipDropRoleAttr                    = "skip_drop_role"
	roleSkipReassignOwnedAttr               = "skip_reassign_owned"
	roleSuperuserAttr                       = "superuser"
	roleValidUntilAttr                      = "valid_until"
	roleRolesAttr                           = "roles"
	roleSearchPathAttr                      = "search_path"
	roleStatementTimeoutAttr                = "statement_timeout"
	roleAssumeRoleAttr                      = "assume_role"
	roleParametersAttr                      = "parameters"
	roleDatabaseParametersAttr              = "database_parameters"

	// Deprecated options
	roleDepEncryptedAttr = "encrypted"
)

// roleReservedParameters are the configuration parameters managed by a
// dedicated attribute, they cannot be set with the parameters attribute.
var roleReservedParameters = map[string]string{
	"search_path":                         roleSearchPathAttr,
	"statement_timeout":                   roleStatementTimeoutAttr,
	"idle_in_transaction_session_timeout": roleIdleInTransactionSessionTimeoutAttr,
	"role":                                roleAssumeRoleAttr,
}

func resourcePostgreSQLRole() *schema.Resource {
	return &schema.Resource{
		Create: PGResourceFunc(resourcePostgreSQLRoleCreate),
		Read:   PGResourceFunc(resourcePostgreSQLRoleRead),
		Update: PGResourceFunc(resourcePostgreSQLRoleUpdate),
		Delete: PGResourceFunc(resourcePostgreSQLRoleDelete),
		Exists: PGResourceExistsFunc(resourcePostgreSQLRoleExists),
		Importer: &schema.ResourceImporter{
			StateContext: resourcePostgreSQLRoleImport,
		},
		CustomizeDiff: customdiff.All(validateRoleDatabaseParameters, validateRoleEncryptedPassword),

		Schema: map[string]*schema.Schema{
			roleNameAttr: {
				Type:        schema.TypeString,
				Required:    true,
				Description: "The name of the role",
			},
			rolePasswordAttr: {
				Type:          schema.TypeString,
				Optional:      true,
				Sensitive:     true,
				ConflictsWith: []string{rolePasswordWOAttr, rolePasswordWOVersionAttr},
				Description:   "Sets the role's password",
			},
			rolePasswordWOAttr: {
				Type:          schema.TypeString,
				Optional:      true,
				Sensitive:     true,
				ConflictsWith: []string{rolePasswordAttr},
				RequiredWith:  []string{rolePasswordWOVersionAttr},
				WriteOnly:     true,
				Description:   "Sets the role's password without storing it in the state file.",
			},
			rolePasswordWOVersionAttr: {
				Type:          schema.TypeString,
				Optional:      true,
				ConflictsWith: []string{rolePasswordAttr},
				RequiredWith:  []string{rolePasswordWOAttr},
				Description:   "Prevents applies from updating the role password on every apply unless the value changes.",
			},
			roleDepEncryptedAttr: {
				Type:       schema.TypeString,
				Optional:   true,
				Deprecated: fmt.Sprintf("Rename PostgreSQL role resource attribute %q to %q", roleDepEncryptedAttr, roleEncryptedPassAttr),
			},
			roleRolesAttr: {
				Type:        schema.TypeSet,
				Optional:    true,
				Elem:        &schema.Schema{Type: schema.TypeString},
				Set:         schema.HashString,
				MinItems:    0,
				Description: "Role(s) to grant to this new role",
			},
			roleSearchPathAttr: {
				Type:        schema.TypeList,
				Optional:    true,
				Elem:        &schema.Schema{Type: schema.TypeString},
				MinItems:    0,
				Description: "Sets the role's search path",
			},
			roleEncryptedPassAttr: {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     true,
				Description: "Control whether the password is stored encrypted in the system catalogs",
			},
			roleValidUntilAttr: {
				Type:     schema.TypeString,
				Optional: true,
				Default:  "infinity",
				// an empty value means no expiry, like infinity (which is what is read back)
				DiffSuppressFunc: func(_, old, new string, _ *schema.ResourceData) bool {
					return old == "infinity" && new == ""
				},
				Description: "Sets a date and time after which the role's password is no longer valid",
			},
			roleConnLimitAttr: {
				Type:         schema.TypeInt,
				Optional:     true,
				Default:      -1,
				Description:  "How many concurrent connections can be made with this role",
				ValidateFunc: validation.IntAtLeast(-1),
			},
			roleSuperuserAttr: {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     false,
				Description: `Determine whether the new role is a "superuser"`,
			},
			roleCreateDBAttr: {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     false,
				Description: "Define a role's ability to create databases",
			},
			roleCreateRoleAttr: {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     false,
				Description: "Determine whether this role will be permitted to create new roles",
			},
			roleIdleInTransactionSessionTimeoutAttr: {
				Type:         schema.TypeInt,
				Optional:     true,
				Description:  "Terminate any session with an open transaction that has been idle for longer than the specified duration in milliseconds (0: the role has no setting of its own)",
				ValidateFunc: validation.IntAtLeast(0),
			},
			roleInheritAttr: {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     true,
				Description: `Determine whether a role "inherits" the privileges of roles it is a member of`,
			},
			roleLoginAttr: {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     false,
				Description: "Determine whether a role is allowed to log in",
			},
			roleReplicationAttr: {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     false,
				Description: "Determine whether a role is allowed to initiate streaming replication or put the system in and out of backup mode",
			},
			roleBypassRLSAttr: {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     false,
				Description: "Determine whether a role bypasses every row-level security (RLS) policy",
			},
			roleSkipDropRoleAttr: {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     false,
				Description: "Skip actually running the DROP ROLE command when removing a ROLE from PostgreSQL",
			},
			roleSkipReassignOwnedAttr: {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     false,
				Description: "Skip actually running the REASSIGN OWNED command when removing a role from PostgreSQL",
			},
			roleStatementTimeoutAttr: {
				Type:         schema.TypeInt,
				Optional:     true,
				Description:  "Abort any statement that takes more than the specified number of milliseconds (0: the role has no setting of its own)",
				ValidateFunc: validation.IntAtLeast(0),
			},
			roleAssumeRoleAttr: {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "Role to switch to at login",
			},
			roleParametersAttr: {
				Type:             schema.TypeMap,
				Optional:         true,
				Computed:         true,
				Elem:             &schema.Schema{Type: schema.TypeString},
				ValidateFunc:     validateConfigParameters(roleReservedParameters),
				DiffSuppressFunc: suppressConfigParametersDiff,
				Description:      "Configuration parameters set for this role (ALTER ROLE ... SET)",
			},
			roleDatabaseParametersAttr: {
				Type:        schema.TypeSet,
				Optional:    true,
				Computed:    true,
				Set:         hashRoleDatabaseParameters,
				Description: "Configuration parameters set for this role in a database (ALTER ROLE ... IN DATABASE ... SET)",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"database": {
							Type:        schema.TypeString,
							Required:    true,
							Description: "The name of the database",
						},
						"parameters": {
							Type:         schema.TypeMap,
							Required:     true,
							Elem:         &schema.Schema{Type: schema.TypeString},
							ValidateFunc: validateConfigParameters(roleReservedParameters),
							Description:  "Configuration parameters set for this role in this database",
						},
					},
				},
			},
		},
	}
}

func resourcePostgreSQLRoleCreate(db *DBConnection, d *schema.ResourceData) error {
	txn, err := startTransaction(db.client, "")
	if err != nil {
		return err
	}
	defer deferredRollback(txn)

	stringOpts := []struct {
		hclKey string
		sqlKey string
	}{
		{roleValidUntilAttr, "VALID UNTIL"}, // always keep this
	}

	// Decide which password attribute (if any) is set and prepend it.
	// NOTE: getWO returns (string, bool) just like d.GetOk.
	if v, ok := d.GetOk(rolePasswordAttr); ok && v.(string) != "" {
		// normal password stored in state
		stringOpts = append(
			[]struct{ hclKey, sqlKey string }{{rolePasswordAttr, "PASSWORD"}},
			stringOpts...,
		)
	} else if _, ok := getWO(d, rolePasswordWOAttr); ok {
		// write-only password
		stringOpts = append(
			[]struct{ hclKey, sqlKey string }{{rolePasswordWOAttr, "PASSWORD"}},
			stringOpts...,
		)
	}

	intOpts := []struct {
		hclKey string
		sqlKey string
	}{
		{roleConnLimitAttr, "CONNECTION LIMIT"},
	}

	type boolOptType struct {
		hclKey        string
		sqlKeyEnable  string
		sqlKeyDisable string
	}
	boolOpts := []boolOptType{
		{roleSuperuserAttr, "SUPERUSER", "NOSUPERUSER"},
		{roleCreateDBAttr, "CREATEDB", "NOCREATEDB"},
		{roleCreateRoleAttr, "CREATEROLE", "NOCREATEROLE"},
		{roleInheritAttr, "INHERIT", "NOINHERIT"},
		{roleLoginAttr, "LOGIN", "NOLOGIN"},
		// roleEncryptedPassAttr is used only when rolePasswordAttr is set.
		// {roleEncryptedPassAttr, "ENCRYPTED", "UNENCRYPTED"},
	}

	if db.featureSupported(featureRLS) {
		boolOpts = append(boolOpts, boolOptType{roleBypassRLSAttr, "BYPASSRLS", "NOBYPASSRLS"})
	}

	if db.featureSupported(featureReplication) {
		boolOpts = append(boolOpts, boolOptType{roleReplicationAttr, "REPLICATION", "NOREPLICATION"})
	}

	createOpts := make([]string, 0, len(stringOpts)+len(intOpts)+len(boolOpts))

	for _, opt := range stringOpts {
		var val string
		var ok bool

		if opt.hclKey == rolePasswordWOAttr {
			v, found := getWO(d, opt.hclKey)
			if found {
				val = v
				if val != "" {
					ok = true
				}
			}
		} else {
			v, found := d.GetOk(opt.hclKey)
			if found {
				val = v.(string)
				if val != "" {
					ok = true
				}
			}
		}

		if !ok {
			continue
		}

		switch opt.hclKey {
		case rolePasswordWOAttr, rolePasswordAttr:
			if strings.ToUpper(val) == "NULL" {
				createOpts = append(createOpts, "PASSWORD NULL")
			} else {
				if db.hashesRolePasswords() {
					if val, err = hashRolePassword(db, txn, val); err != nil {
						return err
					}
				}
				if d.Get(roleEncryptedPassAttr).(bool) {
					createOpts = append(createOpts, "ENCRYPTED")
				} else {
					createOpts = append(createOpts, "UNENCRYPTED")
				}
				createOpts = append(createOpts,
					fmt.Sprintf("%s '%s'", opt.sqlKey, pqQuoteLiteral(val)))
			}

		case roleValidUntilAttr:
			if val == "" || strings.ToLower(val) == "infinity" {
				createOpts = append(createOpts,
					fmt.Sprintf("%s 'infinity'", opt.sqlKey))
			} else {
				createOpts = append(createOpts,
					fmt.Sprintf("%s '%s'", opt.sqlKey, pqQuoteLiteral(val)))
			}

		default:
			createOpts = append(createOpts,
				fmt.Sprintf("%s %s", opt.sqlKey, pq.QuoteIdentifier(val)))
		}
	}

	for _, opt := range intOpts {
		val := d.Get(opt.hclKey).(int)
		createOpts = append(createOpts, fmt.Sprintf("%s %d", opt.sqlKey, val))
	}

	for _, opt := range boolOpts {
		if opt.hclKey == roleEncryptedPassAttr {
			// This attribute is handled above in the stringOpts
			// loop.
			continue
		}
		val := d.Get(opt.hclKey).(bool)
		valStr := opt.sqlKeyDisable
		if val {
			valStr = opt.sqlKeyEnable
		}
		createOpts = append(createOpts, valStr)
	}

	roleName := d.Get(roleNameAttr).(string)
	createStr := strings.Join(createOpts, " ")
	if len(createOpts) > 0 {
		if db.featureSupported(featureCreateRoleWith) {
			createStr = " WITH " + createStr
		} else {
			// NOTE(seanc@): Work around ParAccel/AWS RedShift's ancient fork of PostgreSQL
			createStr = " " + createStr
		}
	}

	sql := fmt.Sprintf("CREATE ROLE %s%s", pq.QuoteIdentifier(roleName), createStr)

	if _, err := txn.Exec(sql); err != nil {
		return fmt.Errorf("error creating role %s: %w", roleName, err)
	}

	if err = grantRoles(txn, d); err != nil {
		return err
	}

	if err = alterSearchPath(txn, d); err != nil {
		return err
	}

	for _, setting := range []string{roleStatementTimeoutAttr, roleIdleInTransactionSessionTimeoutAttr} {
		if err = setRoleTimeout(txn, d, setting); err != nil {
			return err
		}
	}

	if err = setAssumeRole(txn, d); err != nil {
		return err
	}

	if err = setRoleParameters(txn, d); err != nil {
		return err
	}

	if err = setRoleDatabaseParameters(txn, d); err != nil {
		return err
	}

	if err = txn.Commit(); err != nil {
		return fmt.Errorf("could not commit transaction: %w", err)
	}

	d.SetId(roleName)

	return resourcePostgreSQLRoleReadImpl(db, d)
}

func resourcePostgreSQLRoleDelete(db *DBConnection, d *schema.ResourceData) error {
	roleName := d.Get(roleNameAttr).(string)

	txn, err := startTransaction(db.client, "")
	if err != nil {
		return err
	}
	defer deferredRollback(txn)

	if err := pgLockRole(txn, roleName); err != nil {
		return err
	}

	if !d.Get(roleSkipReassignOwnedAttr).(bool) {
		if err := withRolesGranted(txn, []string{roleName}, func() error {
			currentUser := db.client.config.getDatabaseUsername()
			if _, err := txn.Exec(fmt.Sprintf("REASSIGN OWNED BY %s TO %s", pq.QuoteIdentifier(roleName), pq.QuoteIdentifier(currentUser))); err != nil {
				return fmt.Errorf("could not reassign owned by role %s to %s: %w", roleName, currentUser, err)
			}

			if _, err := txn.Exec(fmt.Sprintf("DROP OWNED BY %s", pq.QuoteIdentifier(roleName))); err != nil {
				return fmt.Errorf("could not drop owned by role %s: %w", roleName, err)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	if !d.Get(roleSkipDropRoleAttr).(bool) {
		if _, err := txn.Exec(fmt.Sprintf("DROP ROLE %s", pq.QuoteIdentifier(roleName))); err != nil {
			return fmt.Errorf("could not delete role %s: %w", roleName, err)
		}
	}

	if err := txn.Commit(); err != nil {
		return fmt.Errorf("error committing schema: %w", err)
	}

	d.SetId("")

	return nil
}

func resourcePostgreSQLRoleExists(db *DBConnection, d *schema.ResourceData) (bool, error) {
	var roleName string
	err := db.QueryRow("SELECT rolname FROM pg_catalog.pg_roles WHERE rolname=$1", d.Id()).Scan(&roleName)
	switch {
	case err == sql.ErrNoRows:
		return false, nil
	case err != nil:
		return false, err
	}

	return true, nil
}

func resourcePostgreSQLRoleRead(db *DBConnection, d *schema.ResourceData) error {
	return resourcePostgreSQLRoleReadImpl(db, d)
}

func resourcePostgreSQLRoleReadImpl(db *DBConnection, d *schema.ResourceData) error {
	var roleSuperuser, roleInherit, roleCreateRole, roleCreateDB, roleCanLogin, roleReplication, roleBypassRLS bool
	var roleConnLimit int
	var roleName, roleValidUntil string
	var roleRoles pq.ByteaArray
	// rolconfig is a text array, pq.ByteaArray would fail on values with a backslash
	var roleConfig pq.StringArray

	roleID := d.Id()

	columns := []string{
		"rolname",
		"rolsuper",
		"rolinherit",
		"rolcreaterole",
		"rolcreatedb",
		"rolcanlogin",
		"rolconnlimit",
		`COALESCE(rolvaliduntil::TEXT, 'infinity')`,
		"rolconfig",
	}

	values := []any{
		&roleRoles,
		&roleName,
		&roleSuperuser,
		&roleInherit,
		&roleCreateRole,
		&roleCreateDB,
		&roleCanLogin,
		&roleConnLimit,
		&roleValidUntil,
		&roleConfig,
	}

	if db.featureSupported(featureReplication) {
		columns = append(columns, "rolreplication")
		values = append(values, &roleReplication)
	}

	if db.featureSupported(featureRLS) {
		columns = append(columns, "rolbypassrls")
		values = append(values, &roleBypassRLS)
	}

	roleSQL := fmt.Sprintf(`SELECT ARRAY(
			SELECT pg_get_userbyid(roleid) FROM pg_catalog.pg_auth_members members WHERE member = pg_roles.oid
		), %s
		FROM pg_catalog.pg_roles WHERE rolname=$1`,
		// select columns
		strings.Join(columns, ", "),
	)
	err := db.QueryRow(roleSQL, roleID).Scan(values...)

	switch {
	case err == sql.ErrNoRows:
		log.Printf("[WARN] PostgreSQL ROLE (%s) not found", roleID)
		d.SetId("")
		return nil
	case err != nil:
		return fmt.Errorf("error reading ROLE: %w", err)
	}

	d.Set(roleNameAttr, roleName)
	d.Set(roleConnLimitAttr, roleConnLimit)
	d.Set(roleCreateDBAttr, roleCreateDB)
	d.Set(roleCreateRoleAttr, roleCreateRole)
	d.Set(roleEncryptedPassAttr, true)
	d.Set(roleInheritAttr, roleInherit)
	d.Set(roleLoginAttr, roleCanLogin)
	d.Set(roleSkipDropRoleAttr, d.Get(roleSkipDropRoleAttr).(bool))
	d.Set(roleSkipReassignOwnedAttr, d.Get(roleSkipReassignOwnedAttr).(bool))
	d.Set(roleSuperuserAttr, roleSuperuser)
	d.Set(roleValidUntilAttr, roleValidUntil)
	d.Set(roleReplicationAttr, roleReplication)
	d.Set(roleBypassRLSAttr, roleBypassRLS)
	d.Set(roleRolesAttr, pgArrayToSet(roleRoles))
	d.Set(roleSearchPathAttr, readSearchPath(roleConfig))
	d.Set(roleAssumeRoleAttr, readAssumeRole(roleConfig))
	d.Set(roleParametersAttr, parseConfigParameters(roleConfig, roleReservedParameters))
	if err := readRoleDatabaseParameters(db, d); err != nil {
		return err
	}

	for _, attr := range []string{roleStatementTimeoutAttr, roleIdleInTransactionSessionTimeoutAttr} {
		timeout, err := readRoleTimeout(roleConfig, attr)
		if err != nil {
			return err
		}
		d.Set(attr, timeout)
	}

	d.SetId(roleName)

	if _, ok := d.GetOk(rolePasswordAttr); ok {
		password, err := readRolePassword(db, d, roleCanLogin)
		if err != nil {
			return err
		}
		d.Set(rolePasswordAttr, password)
	}
	return nil
}

// readSearchPath searches for a search_path entry in the rolconfig array.
// In case no such value is present, it returns nil.
func readSearchPath(roleConfig pq.StringArray) []string {
	for _, v := range roleConfig {
		config := string(v)
		if strings.HasPrefix(config, roleSearchPathAttr) {
			var result = strings.Split(strings.TrimPrefix(config, roleSearchPathAttr+"="), ", ")
			for i := range result {
				result[i] = strings.Trim(result[i], `"`)
			}
			return result
		}
	}
	return nil
}

// readRoleTimeout returns, in milliseconds, the setting (statement_timeout or
// idle_in_transaction_session_timeout) in the rolconfig array, or 0 when the role has
// no setting of its own. A setting of 0 (set outside of Terraform) is 0 too: see setRoleTimeout.
func readRoleTimeout(roleConfig pq.StringArray, setting string) (int, error) {
	for _, config := range roleConfig {
		// the name of the setting, not a custom one which starts with it (statement_timeout.x)
		if name, value, found := strings.Cut(config, "="); found && name == setting {
			ms, err := parseMillisecondsSetting(value)
			if err != nil {
				return 0, fmt.Errorf("error reading %s: %w", setting, err)
			}
			return ms, nil
		}
	}
	return 0, nil
}

type millisecondsUnit struct {
	name         string
	milliseconds float64
}

// millisecondsUnits are the units of a setting in milliseconds, from the largest to the
// smallest, with their value in milliseconds (time_unit_conversion_table in guc.c).
var millisecondsUnits = []millisecondsUnit{
	{"d", 1000 * 60 * 60 * 24},
	{"h", 1000 * 60 * 60},
	{"min", 1000 * 60},
	{"s", 1000},
	{"ms", 1},
	{"us", 1.0 / 1000},
}

// parseMillisecondsSetting returns the value, in milliseconds, of a setting whose unit is the
// millisecond (statement_timeout, idle_in_transaction_session_timeout) as PostgreSQL stores it
// in rolconfig: as it was written (30000, 2min, 1.5 s), once it was accepted by parse_int
// (guc.c) for an integer from 0 to INT_MAX. parse_int reads:
//   - a number: an integer like strtol(value, &end, 0) (an octal 010 is 8, a hexadecimal
//     0x10 is 16, a binary 0b10 is 2) or, when the integer is followed by a decimal point or
//     an exponent, a number like strtod (1.5, 1e3, .5, 0x1.8), with spaces before it;
//   - an optional unit after it, case sensitive, with spaces before and after it: us, ms, s,
//     min, h, d. A fractional value is rounded to the next smaller unit (1.0001s is 1000 ms);
//   - the result is rounded to the nearest integer, ties to even (2.5 is 2, 500us is 0).
//
// strtol is the one of a 64-bit Linux server with glibc 2.38 or later (C23 with _GNU_SOURCE,
// like PostgreSQL): long has 64 bits and 0b10 is binary. An older C library refuses 0b10, so
// PostgreSQL never stores it there.
func parseMillisecondsSetting(value string) (int, error) {
	number, end, overflow := scanCLong(value)
	if overflow || (end < len(value) && strings.ContainsRune(".eE", rune(value[end]))) {
		var err error
		if number, end, err = scanCDouble(value); err != nil {
			return 0, fmt.Errorf("invalid value %q: %w", value, err)
		}
	}
	if end == 0 {
		return 0, fmt.Errorf("invalid value %q: not a number", value)
	}

	if unit := strings.TrimLeft(value[end:], cSpaces); unit != "" {
		// the unit is at most 3 characters which are not spaces, followed by spaces only
		n := 0
		for n < len(unit) && n < 3 && !isCSpace(unit[n]) {
			n++
		}
		name := unit[:n]
		if strings.TrimLeft(unit[n:], cSpaces) != "" {
			name = ""
		}
		i := slices.IndexFunc(millisecondsUnits, func(u millisecondsUnit) bool { return u.name == name })
		if i < 0 {
			return 0, fmt.Errorf(`invalid value %q: the valid units are "us", "ms", "s", "min", "h" and "d"`, value)
		}
		// (the conversions to float64 prevent a fused multiply-add: PostgreSQL rounds each operation)
		number = float64(number * millisecondsUnits[i].milliseconds)
		if i+1 < len(millisecondsUnits) {
			smaller := millisecondsUnits[i+1].milliseconds
			number = float64(math.RoundToEven(number/smaller) * smaller)
		}
	}

	number = math.RoundToEven(number)
	if !(number >= 0 && number <= math.MaxInt32) {
		return 0, fmt.Errorf("invalid value %q: it is not between 0 and %d milliseconds", value, math.MaxInt32)
	}
	return int(number), nil
}

// cSpaces are the characters for which isspace is true in the C locale.
const cSpaces = " \t\n\v\f\r"

func isCSpace(c byte) bool {
	return strings.IndexByte(cSpaces, c) >= 0
}

// digitValue returns the value of a decimal or hexadecimal digit, or -1.
func digitValue(c byte) int {
	switch {
	case '0' <= c && c <= '9':
		return int(c - '0')
	case 'a' <= c && c <= 'f':
		return int(c-'a') + 10
	case 'A' <= c && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// scanCLong reads the integer at the start of s like strtol(s, &end, 0) with a 64-bit long:
// spaces, an optional sign, then a hexadecimal (0x1f), binary (0b101), octal (017) or decimal integer. It
// returns the integer, the length which is read (0 when there is no integer) and whether the
// integer overflows a long.
func scanCLong(s string) (float64, int, bool) {
	i := 0
	for i < len(s) && isCSpace(s[i]) {
		i++
	}
	negative := i < len(s) && s[i] == '-'
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		i++
	}
	base := 10
	if i < len(s) && s[i] == '0' {
		// "0x" which is not followed by a hexadecimal digit is the integer 0, "0b" too
		switch {
		case i+2 < len(s) && (s[i+1] == 'x' || s[i+1] == 'X') && digitValue(s[i+2]) >= 0:
			base = 16
			i += 2
		case i+2 < len(s) && (s[i+1] == 'b' || s[i+1] == 'B') && (s[i+2] == '0' || s[i+2] == '1'):
			base = 2
			i += 2
		default:
			base = 8
		}
	}
	limit := uint64(math.MaxInt64)
	if negative {
		limit++
	}
	var n uint64
	overflow := false
	start := i
	for ; i < len(s); i++ {
		digit := digitValue(s[i])
		if digit < 0 || digit >= base {
			break
		}
		if n > (limit-uint64(digit))/uint64(base) {
			overflow = true
		} else {
			n = n*uint64(base) + uint64(digit)
		}
	}
	if i == start {
		return 0, 0, false
	}
	number := float64(n)
	if negative {
		number = -number
	}
	return number, i, overflow
}

// scanCDouble reads the number at the start of s like strtod(s, &end): spaces, an optional
// sign, then a decimal number with an optional exponent (1.5, .5, 1., 1e-3) or a hexadecimal
// one with an optional binary exponent (0x1.8, 0x1p4). It returns the number and the length
// which is read (0 when there is no number), or an error when the number overflows a double.
// (parse_int never reads the infinities and NaN of strtod: strtol stops before them.)
func scanCDouble(s string) (float64, int, error) {
	i := 0
	for i < len(s) && isCSpace(s[i]) {
		i++
	}
	start := i
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		i++
	}
	// mantissa returns the position after the digits of the base from j, with one decimal
	// point, and how many digits there are
	mantissa := func(j, base int) (int, int) {
		n := 0
		for point := false; j < len(s); j++ {
			if s[j] == '.' && !point {
				point = true
				continue
			}
			if digit := digitValue(s[j]); digit < 0 || digit >= base {
				break
			}
			n++
		}
		return j, n
	}

	var end, n int
	hex := i+1 < len(s) && s[i] == '0' && (s[i+1] == 'x' || s[i+1] == 'X')
	if hex {
		end, n = mantissa(i+2, 16)
	}
	// (strconv needs the binary exponent of a hexadecimal number)
	exponent, suffix := "pP", "p0"
	if n == 0 {
		// a decimal number, or the 0 of "0x" without a hexadecimal digit
		end, n = mantissa(i, 10)
		exponent, suffix = "eE", ""
	}
	if n == 0 {
		return 0, 0, nil
	}
	if end < len(s) && strings.IndexByte(exponent, s[end]) >= 0 {
		k := end + 1
		if k < len(s) && (s[k] == '-' || s[k] == '+') {
			k++
		}
		digits := k
		for digits < len(s) && '0' <= s[digits] && s[digits] <= '9' {
			digits++
		}
		if digits > k {
			end, suffix = digits, ""
		}
	}

	number, err := strconv.ParseFloat(s[start:end]+suffix, 64)
	if err != nil {
		// an overflow. Go reads an underflow (1e-400) as 0 or as a subnormal number without an
		// error, where strtod fails with ERANGE: PostgreSQL refuses such a value, so it is never
		// in rolconfig.
		return 0, 0, err
	}
	return number, end, nil
}

// readAssumeRole searches for a role entry in the rolconfig array.
// In case no such value is present, it returns empty string.
func readAssumeRole(roleConfig pq.StringArray) string {
	var res string
	var assumeRoleAttr = "role"
	for _, v := range roleConfig {
		config := string(v)
		if strings.HasPrefix(config, assumeRoleAttr) {
			res = strings.TrimPrefix(config, assumeRoleAttr+"=")
		}
	}
	return res
}

// readRolePassword reads password either from Postgres if admin user is a superuser
// or only from Terraform state.
func readRolePassword(db *DBConnection, d *schema.ResourceData, roleCanLogin bool) (string, error) {
	statePassword := d.Get(rolePasswordAttr).(string)

	// Role which cannot login does not have password in pg_shadow.
	// Also, if user specifies that admin is not a superuser we don't try to read pg_shadow
	// (only superuser can read pg_shadow)
	if !roleCanLogin || !db.client.config.Superuser {
		return statePassword, nil
	}

	// Otherwise we check if connected user is really a superuser
	// (in order to warn user instead of having a permission denied error)
	superuser, err := db.isSuperuser()
	if err != nil {
		return "", err
	}
	if !superuser {
		return "", fmt.Errorf(
			"could not read role password from Postgres as "+
				"connected user %s is not a SUPERUSER. "+
				"You can set `superuser = false` in the provider configuration "+
				"so it will not try to read the password from Postgres",
			db.client.config.getDatabaseUsername(),
		)
	}

	var rolePassword string
	err = db.QueryRow("SELECT COALESCE(passwd, '') FROM pg_catalog.pg_shadow AS s WHERE s.usename = $1", d.Id()).Scan(&rolePassword)
	switch {
	case err == sql.ErrNoRows:
		// They don't have a password
		return "", nil
	case err != nil:
		return "", fmt.Errorf("error reading role: %w", err)
	}
	// "NULL" removes the password: the role has none in the catalog
	if strings.ToUpper(statePassword) == "NULL" && rolePassword == "" {
		return statePassword, nil
	}
	// If the password isn't already in md5 format, but hashing the input
	// matches the password in the database for the user, they are the same
	if statePassword != "" && !strings.HasPrefix(statePassword, "md5") && !strings.HasPrefix(statePassword, "SCRAM-SHA-256") {
		if strings.HasPrefix(rolePassword, "md5") {
			hasher := md5.New()
			if _, err := hasher.Write([]byte(statePassword + d.Id())); err != nil {
				return "", err
			}
			hashedPassword := "md5" + hex.EncodeToString(hasher.Sum(nil))

			if hashedPassword == rolePassword {
				// The passwords are actually the same
				// make Terraform think they are the same
				return statePassword, nil
			}
		}
		if strings.HasPrefix(rolePassword, "SCRAM-SHA-256") {
			return statePassword, nil
			// TODO : implement scram-sha-256 challenge request to the server
		}
	}
	return rolePassword, nil
}

func resourcePostgreSQLRoleUpdate(db *DBConnection, d *schema.ResourceData) error {
	txn, err := startTransaction(db.client, "")
	if err != nil {
		return err
	}
	defer deferredRollback(txn)

	oldName, _ := d.GetChange(roleNameAttr)
	if err := pgLockRole(txn, oldName.(string)); err != nil {
		return err
	}

	if err := setRoleName(txn, d); err != nil {
		return err
	}

	if err := setRolePassword(db, txn, d); err != nil {
		return err
	}

	if err := setRoleBypassRLS(db, txn, d); err != nil {
		return err
	}

	if err := setRoleConnLimit(txn, d); err != nil {
		return err
	}

	if err := setRoleCreateDB(txn, d); err != nil {
		return err
	}

	if err := setRoleCreateRole(txn, d); err != nil {
		return err
	}

	if err := setRoleInherit(txn, d); err != nil {
		return err
	}

	if err := setRoleLogin(txn, d); err != nil {
		return err
	}

	if err := setRoleReplication(txn, d); err != nil {
		return err
	}

	if err := setRoleSuperuser(txn, d); err != nil {
		return err
	}

	if err := setRoleValidUntil(txn, d); err != nil {
		return err
	}

	// applying roles: revoke the ones which are removed, grant the added ones.
	// The memberships which are not changed are kept as they are, they can have
	// options which are managed with postgresql_grant_role.
	if err = changeRoles(txn, d); err != nil {
		return err
	}

	if err = alterSearchPath(txn, d); err != nil {
		return err
	}

	for _, setting := range []string{roleStatementTimeoutAttr, roleIdleInTransactionSessionTimeoutAttr} {
		if err = setRoleTimeout(txn, d, setting); err != nil {
			return err
		}
	}

	if err = setAssumeRole(txn, d); err != nil {
		return err
	}

	if err = setRoleParameters(txn, d); err != nil {
		return err
	}

	if err = setRoleDatabaseParameters(txn, d); err != nil {
		return err
	}

	if err = txn.Commit(); err != nil {
		return fmt.Errorf("could not commit transaction: %w", err)
	}

	return resourcePostgreSQLRoleReadImpl(db, d)
}

func setRoleName(txn *sql.Tx, d *schema.ResourceData) error {
	if !d.HasChange(roleNameAttr) {
		return nil
	}

	oraw, nraw := d.GetChange(roleNameAttr)
	o := oraw.(string)
	n := nraw.(string)
	if n == "" {
		return errors.New("error setting role name to an empty string")
	}

	sql := fmt.Sprintf("ALTER ROLE %s RENAME TO %s", pq.QuoteIdentifier(o), pq.QuoteIdentifier(n))
	if _, err := txn.Exec(sql); err != nil {
		return fmt.Errorf("error updating role NAME: %w", err)
	}

	d.SetId(n)

	return nil
}

func setRolePassword(db *DBConnection, txn *sql.Tx, d *schema.ResourceData) error {

	// Early exit if password WO and version are set, and version has not changed
	if _, ok := getWO(d, rolePasswordWOAttr); ok {
		if !d.HasChange(rolePasswordWOVersionAttr) {
			return nil
		}
	} else {
		// Only for regular password attribute: exit if neither password nor role name changed
		if !d.HasChange(rolePasswordAttr) && !d.HasChange(roleNameAttr) {
			return nil
		}
	}

	roleName := d.Get(roleNameAttr).(string)

	var password string
	if v, ok := getWO(d, rolePasswordWOAttr); ok {
		password = v // use the value from password_wo and reset the password state.
		d.Set(rolePasswordAttr, "")
	} else if v, ok := d.GetOk(rolePasswordAttr); ok && v.(string) != "" {
		password = v.(string) // use the clear-text password
	} else {
		// Nothing to set
		return nil
	}

	sql := fmt.Sprintf("ALTER ROLE %s PASSWORD NULL", pq.QuoteIdentifier(roleName))
	if strings.ToUpper(password) != "NULL" {
		if db.hashesRolePasswords() {
			var err error
			if password, err = hashRolePassword(db, txn, password); err != nil {
				return err
			}
		}
		sql = fmt.Sprintf("ALTER ROLE %s PASSWORD '%s'", pq.QuoteIdentifier(roleName), pqQuoteLiteral(password))
	}
	if _, err := txn.Exec(sql); err != nil {
		return fmt.Errorf("error updating role password: %w", err)
	}

	return nil
}

// hashesRolePasswords returns true if the provider hashes the passwords of the
// roles itself instead of sending them in clear-text.
// It is the default as soon as the server supports SCRAM-SHA-256; it is refused
// by hashRolePassword when it is asked for explicitly on a server which does not.
func (db *DBConnection) hashesRolePasswords() bool {
	switch db.client.config.PasswordAuthentication {
	case "password":
		return false
	case "scram-sha-256":
		return true
	default:
		return db.featureSupported(featureScramSHA256)
	}
}

// hashRolePassword hashes a clear-text password with SCRAM-SHA-256, the way
// PostgreSQL would hash it, so it is not sent in clear-text in the
// CREATE ROLE / ALTER ROLE statement (which the server may log).
// A password which is already hashed is returned as-is.
func hashRolePassword(db *DBConnection, txn *sql.Tx, password string) (string, error) {
	if !db.featureSupported(featureScramSHA256) {
		return "", errors.New(`password_authentication = "scram-sha-256" requires PostgreSQL 10 or later`)
	}

	if isHashedPassword(password) {
		return password, nil
	}

	iterations := scramSHA256DefaultIterations
	if db.featureSupported(featureScramIterations) {
		if err := txn.QueryRow("SHOW scram_iterations").Scan(&iterations); err != nil {
			return "", fmt.Errorf("could not read scram_iterations: %w", err)
		}
	}

	salt, err := newScramSHA256Salt()
	if err != nil {
		return "", err
	}

	return scramSHA256Password(password, salt, iterations)
}

func setRoleBypassRLS(db *DBConnection, txn *sql.Tx, d *schema.ResourceData) error {
	if !d.HasChange(roleBypassRLSAttr) {
		return nil
	}

	if !db.featureSupported(featureRLS) {
		return fmt.Errorf("PostgreSQL client is talking with a server (%q) that does not support PostgreSQL Row-Level Security", db.version.String())
	}

	bypassRLS := d.Get(roleBypassRLSAttr).(bool)
	tok := "NOBYPASSRLS"
	if bypassRLS {
		tok = "BYPASSRLS"
	}
	roleName := d.Get(roleNameAttr).(string)
	sql := fmt.Sprintf("ALTER ROLE %s WITH %s", pq.QuoteIdentifier(roleName), tok)
	if _, err := txn.Exec(sql); err != nil {
		return fmt.Errorf("error updating role BYPASSRLS: %w", err)
	}

	return nil
}

func setRoleConnLimit(txn *sql.Tx, d *schema.ResourceData) error {
	if !d.HasChange(roleConnLimitAttr) {
		return nil
	}

	connLimit := d.Get(roleConnLimitAttr).(int)
	roleName := d.Get(roleNameAttr).(string)
	sql := fmt.Sprintf("ALTER ROLE %s CONNECTION LIMIT %d", pq.QuoteIdentifier(roleName), connLimit)
	if _, err := txn.Exec(sql); err != nil {
		return fmt.Errorf("error updating role CONNECTION LIMIT: %w", err)
	}

	return nil
}

func setRoleCreateDB(txn *sql.Tx, d *schema.ResourceData) error {
	if !d.HasChange(roleCreateDBAttr) {
		return nil
	}

	createDB := d.Get(roleCreateDBAttr).(bool)
	tok := "NOCREATEDB"
	if createDB {
		tok = "CREATEDB"
	}
	roleName := d.Get(roleNameAttr).(string)
	sql := fmt.Sprintf("ALTER ROLE %s WITH %s", pq.QuoteIdentifier(roleName), tok)
	if _, err := txn.Exec(sql); err != nil {
		return fmt.Errorf("error updating role CREATEDB: %w", err)
	}

	return nil
}

func setRoleCreateRole(txn *sql.Tx, d *schema.ResourceData) error {
	if !d.HasChange(roleCreateRoleAttr) {
		return nil
	}

	createRole := d.Get(roleCreateRoleAttr).(bool)
	tok := "NOCREATEROLE"
	if createRole {
		tok = "CREATEROLE"
	}
	roleName := d.Get(roleNameAttr).(string)
	sql := fmt.Sprintf("ALTER ROLE %s WITH %s", pq.QuoteIdentifier(roleName), tok)
	if _, err := txn.Exec(sql); err != nil {
		return fmt.Errorf("error updating role CREATEROLE: %w", err)
	}

	return nil
}

func setRoleInherit(txn *sql.Tx, d *schema.ResourceData) error {
	if !d.HasChange(roleInheritAttr) {
		return nil
	}

	inherit := d.Get(roleInheritAttr).(bool)
	tok := "NOINHERIT"
	if inherit {
		tok = "INHERIT"
	}
	roleName := d.Get(roleNameAttr).(string)
	sql := fmt.Sprintf("ALTER ROLE %s WITH %s", pq.QuoteIdentifier(roleName), tok)
	if _, err := txn.Exec(sql); err != nil {
		return fmt.Errorf("error updating role INHERIT: %w", err)
	}

	return nil
}

func setRoleLogin(txn *sql.Tx, d *schema.ResourceData) error {
	if !d.HasChange(roleLoginAttr) {
		return nil
	}

	login := d.Get(roleLoginAttr).(bool)
	tok := "NOLOGIN"
	if login {
		tok = "LOGIN"
	}
	roleName := d.Get(roleNameAttr).(string)
	sql := fmt.Sprintf("ALTER ROLE %s WITH %s", pq.QuoteIdentifier(roleName), tok)
	if _, err := txn.Exec(sql); err != nil {
		return fmt.Errorf("error updating role LOGIN: %w", err)
	}

	return nil
}

func setRoleReplication(txn *sql.Tx, d *schema.ResourceData) error {
	if !d.HasChange(roleReplicationAttr) {
		return nil
	}

	replication := d.Get(roleReplicationAttr).(bool)
	tok := "NOREPLICATION"
	if replication {
		tok = "REPLICATION"
	}
	roleName := d.Get(roleNameAttr).(string)
	sql := fmt.Sprintf("ALTER ROLE %s WITH %s", pq.QuoteIdentifier(roleName), tok)
	if _, err := txn.Exec(sql); err != nil {
		return fmt.Errorf("error updating role REPLICATION: %w", err)
	}

	return nil
}

func setRoleSuperuser(txn *sql.Tx, d *schema.ResourceData) error {
	if !d.HasChange(roleSuperuserAttr) {
		return nil
	}

	superuser := d.Get(roleSuperuserAttr).(bool)
	tok := "NOSUPERUSER"
	if superuser {
		tok = "SUPERUSER"
	}
	roleName := d.Get(roleNameAttr).(string)
	sql := fmt.Sprintf("ALTER ROLE %s WITH %s", pq.QuoteIdentifier(roleName), tok)
	if _, err := txn.Exec(sql); err != nil {
		return fmt.Errorf("error updating role SUPERUSER: %w", err)
	}

	return nil
}

func setRoleValidUntil(txn *sql.Tx, d *schema.ResourceData) error {
	if !d.HasChange(roleValidUntilAttr) {
		return nil
	}

	// no expiry: an empty value is the same as the default, infinity
	validUntil := d.Get(roleValidUntilAttr).(string)
	if validUntil == "" || strings.ToLower(validUntil) == "infinity" {
		validUntil = "infinity"
	}

	roleName := d.Get(roleNameAttr).(string)
	sql := fmt.Sprintf("ALTER ROLE %s VALID UNTIL '%s'", pq.QuoteIdentifier(roleName), pqQuoteLiteral(validUntil))
	if _, err := txn.Exec(sql); err != nil {
		return fmt.Errorf("error updating role VALID UNTIL: %w", err)
	}

	return nil
}

// changeRoles revokes the roles which are not in the resource anymore and grants the new ones.
func changeRoles(txn *sql.Tx, d *schema.ResourceData) error {
	if !d.HasChange(roleRolesAttr) {
		return nil
	}

	role := d.Get(roleNameAttr).(string)
	oldRoles, newRoles := d.GetChange(roleRolesAttr)
	removed := oldRoles.(*schema.Set).Difference(newRoles.(*schema.Set)).List()
	added := newRoles.(*schema.Set).Difference(oldRoles.(*schema.Set)).List()

	for _, revokedRole := range removed {
		// The role can have been dropped (with its memberships) in the same apply
		var member bool
		err := txn.QueryRow(`SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members
			WHERE pg_get_userbyid(roleid) = $1 AND pg_get_userbyid(member) = $2)`, revokedRole, role).Scan(&member)
		if err != nil {
			return fmt.Errorf("could not read the membership of %s in %s: %w", role, revokedRole, err)
		}
		if !member {
			continue
		}

		query := fmt.Sprintf("REVOKE %s FROM %s", pq.QuoteIdentifier(revokedRole.(string)), pq.QuoteIdentifier(role))
		if _, err := txn.Exec(query); err != nil {
			return fmt.Errorf("could not revoke role %s from %s: %w", revokedRole, role, err)
		}
	}

	for _, grantedRole := range added {
		query := fmt.Sprintf("GRANT %s TO %s", pq.QuoteIdentifier(grantedRole.(string)), pq.QuoteIdentifier(role))
		if _, err := txn.Exec(query); err != nil {
			return fmt.Errorf("could not grant role %s to %s: %w", grantedRole, role, err)
		}
	}

	return nil
}

func grantRoles(txn *sql.Tx, d *schema.ResourceData) error {
	role := d.Get(roleNameAttr).(string)

	for _, grantingRole := range d.Get("roles").(*schema.Set).List() {
		query := fmt.Sprintf(
			"GRANT %s TO %s", pq.QuoteIdentifier(grantingRole.(string)), pq.QuoteIdentifier(role),
		)
		if _, err := txn.Exec(query); err != nil {
			return fmt.Errorf("could not grant role %s to %s: %w", grantingRole, role, err)
		}
	}
	return nil
}

func alterSearchPath(txn *sql.Tx, d *schema.ResourceData) error {
	role := d.Get(roleNameAttr).(string)
	searchPathInterface := d.Get(roleSearchPathAttr).([]any)

	var searchPathString []string
	if len(searchPathInterface) > 0 {
		searchPathString = make([]string, len(searchPathInterface))
		for i, searchPathPart := range searchPathInterface {
			if strings.Contains(searchPathPart.(string), ", ") {
				return fmt.Errorf("search_path cannot contain `, `: %v", searchPathPart)
			}
			searchPathString[i] = pq.QuoteIdentifier(searchPathPart.(string))
		}
	} else {
		searchPathString = []string{"DEFAULT"}
	}
	searchPath := strings.Join(searchPathString[:], ", ")

	query := fmt.Sprintf(
		"ALTER ROLE %s SET search_path TO %s", pq.QuoteIdentifier(role), searchPath,
	)
	if _, err := txn.Exec(query); err != nil {
		return fmt.Errorf("could not set search_path %s for %s: %w", searchPath, role, err)
	}
	return nil
}

// setRoleTimeout sets the setting (statement_timeout or idle_in_transaction_session_timeout,
// in milliseconds) of the role, or resets it with 0.
//
// 0 resets the setting: this provider does not set PostgreSQL's 0 (no timeout) for a role,
// because in its schema 0 means no setting of the role, like no value, as it always has. The
// SDK (terraform-plugin-sdk v2) has no null for an integer: an absent attribute is 0 in the
// plan and in the state, and a change between no value and 0 is never planned. Telling them
// apart would need another value for no setting (e.g. -1) in the state of every role, which
// would change existing roles on an upgrade of the provider.
func setRoleTimeout(txn *sql.Tx, d *schema.ResourceData, setting string) error {
	if !d.HasChange(setting) {
		return nil
	}

	roleName := d.Get(roleNameAttr).(string)
	sql := fmt.Sprintf("ALTER ROLE %s RESET %s", pq.QuoteIdentifier(roleName), setting)
	if timeout := d.Get(setting).(int); timeout != 0 {
		sql = fmt.Sprintf("ALTER ROLE %s SET %s TO %d", pq.QuoteIdentifier(roleName), setting, timeout)
	}
	if _, err := txn.Exec(sql); err != nil {
		return fmt.Errorf("could not set %s of role %s: %w", setting, roleName, err)
	}
	return nil
}

func setAssumeRole(txn *sql.Tx, d *schema.ResourceData) error {
	if !d.HasChange(roleAssumeRoleAttr) {
		return nil
	}

	roleName := d.Get(roleNameAttr).(string)
	assumeRole := d.Get(roleAssumeRoleAttr).(string)
	if assumeRole != "" {
		sql := fmt.Sprintf(
			"ALTER ROLE %s SET ROLE TO %s", pq.QuoteIdentifier(roleName), pq.QuoteIdentifier(assumeRole),
		)
		if _, err := txn.Exec(sql); err != nil {
			return fmt.Errorf("could not set role %s for %s: %w", assumeRole, roleName, err)
		}
	} else {
		sql := fmt.Sprintf(
			"ALTER ROLE %s RESET ROLE", pq.QuoteIdentifier(roleName),
		)
		if _, err := txn.Exec(sql); err != nil {
			return fmt.Errorf("could not reset role for %s: %w", roleName, err)
		}
	}
	return nil
}

func setRoleParameters(txn *sql.Tx, d *schema.ResourceData) error {
	if !d.HasChange(roleParametersAttr) {
		return nil
	}

	roleName := d.Get(roleNameAttr).(string)
	oldParams, newParams := d.GetChange(roleParametersAttr)

	return alterConfigParameters(txn, "ROLE", roleName, oldParams.(map[string]any), newParams.(map[string]any))
}

// roleDatabaseParameters returns the parameters set for the role in each database.
func roleDatabaseParameters(set *schema.Set) (map[string]map[string]any, error) {
	result := make(map[string]map[string]any, set.Len())
	for _, v := range set.List() {
		block := v.(map[string]any)
		database := block["database"].(string)
		if _, ok := result[database]; ok {
			return nil, fmt.Errorf("%s: the database %q is defined twice", roleDatabaseParametersAttr, database)
		}
		parameters, _ := block["parameters"].(map[string]any)
		if parameters == nil {
			parameters = map[string]any{}
		}
		result[database] = parameters
	}
	return result, nil
}

// validateRoleEncryptedPassword refuses encrypted_password = false at plan time: since
// PostgreSQL 10, the server refuses UNENCRYPTED PASSWORD. The attribute is kept
// (true is its default) so that the existing configurations do not change.
func validateRoleEncryptedPassword(_ context.Context, d *schema.ResourceDiff, meta any) error {
	if d.Get(roleEncryptedPassAttr).(bool) {
		return nil
	}
	// the server version is needed: if the server cannot be reached, the apply tells
	if db, err := meta.(*Client).Connect(); err == nil && !db.featureSupported(featureScramSHA256) {
		return nil
	}
	return fmt.Errorf("%s = false is not supported: PostgreSQL no longer stores unencrypted passwords "+
		"(UNENCRYPTED PASSWORD is no longer supported since PostgreSQL 10): remove the attribute or set it to true", roleEncryptedPassAttr)
}

func validateRoleDatabaseParameters(_ context.Context, d *schema.ResourceDiff, _ any) error {
	set, ok := d.Get(roleDatabaseParametersAttr).(*schema.Set)
	if !ok {
		return nil
	}
	_, err := roleDatabaseParameters(set)
	return err
}

// hashRoleDatabaseParameters identifies a database_parameters block by its database
// and its parameters. The lists of the list parameters are compared element by element
// because PostgreSQL does not store them the way they are written.
func hashRoleDatabaseParameters(v any) int {
	block := v.(map[string]any)
	parameters, _ := block["parameters"].(map[string]any)
	names := make([]string, 0, len(parameters))
	for name := range parameters {
		names = append(names, name)
	}
	sort.Strings(names)

	var b strings.Builder
	fmt.Fprintf(&b, "%s;", block["database"])
	for _, name := range names {
		value, _ := parameters[name].(string)
		if listQuoteParameters[name] {
			value = strings.Join(splitListParameter(value), "\x00")
		}
		fmt.Fprintf(&b, "%s=%s;", name, value)
	}
	return schema.HashString(b.String())
}

// resourcePostgreSQLRoleImport puts the databases in which the role has parameters in
// the state: Read only reads the databases which are already in the resource.
func resourcePostgreSQLRoleImport(_ context.Context, d *schema.ResourceData, meta any) ([]*schema.ResourceData, error) {
	db, err := meta.(*Client).Connect()
	if err != nil {
		return nil, err
	}

	rows, err := db.Query(`SELECT d.datname FROM pg_catalog.pg_db_role_setting AS s
		JOIN pg_catalog.pg_database AS d ON d.oid = s.setdatabase
		JOIN pg_catalog.pg_roles AS r ON r.oid = s.setrole
		WHERE r.rolname = $1 ORDER BY d.datname`, d.Id())
	if err != nil {
		return nil, fmt.Errorf("error reading the databases of role %s: %w", d.Id(), err)
	}
	defer func() { _ = rows.Close() }()

	var blocks []any
	for rows.Next() {
		var database string
		if err := rows.Scan(&database); err != nil {
			return nil, err
		}
		blocks = append(blocks, map[string]any{"database": database, "parameters": map[string]any{}})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := d.Set(roleDatabaseParametersAttr, blocks); err != nil {
		return nil, err
	}

	return []*schema.ResourceData{d}, nil
}

func readRoleDatabaseConfig(db QueryAble, roleName, database string) (map[string]any, error) {
	var config pq.StringArray
	err := db.QueryRow(`SELECT COALESCE((
		SELECT s.setconfig FROM pg_catalog.pg_db_role_setting AS s
		JOIN pg_catalog.pg_database AS d ON d.oid = s.setdatabase
		JOIN pg_catalog.pg_roles AS r ON r.oid = s.setrole
		WHERE d.datname = $1 AND r.rolname = $2
	), '{}'::text[])`, database, roleName).Scan(&config)
	if err != nil {
		return nil, fmt.Errorf("error reading parameters of role %s in database %s: %w", roleName, database, err)
	}
	return parseConfigParameters(config, roleReservedParameters), nil
}

// readRoleDatabaseParameters reads the parameters of the databases which are in
// the resource: the other databases are not managed.
func readRoleDatabaseParameters(db QueryAble, d *schema.ResourceData) error {
	set, ok := d.Get(roleDatabaseParametersAttr).(*schema.Set)
	if !ok {
		return nil
	}
	known, err := roleDatabaseParameters(set)
	if err != nil {
		return err
	}

	blocks := make([]any, 0, len(known))
	for database, previous := range known {
		stored, err := readRoleDatabaseConfig(db, d.Id(), database)
		if err != nil {
			return err
		}
		// keep the way a list is written if it is the same list
		for name, value := range stored {
			if prev, ok := previous[name].(string); ok && listQuoteParameters[name] {
				if v, _ := value.(string); slices.Equal(splitListParameter(prev), splitListParameter(v)) {
					stored[name] = prev
				}
			}
		}
		blocks = append(blocks, map[string]any{"database": database, "parameters": stored})
	}
	return d.Set(roleDatabaseParametersAttr, blocks)
}

func setRoleDatabaseParameters(txn *sql.Tx, d *schema.ResourceData) error {
	if !d.HasChange(roleDatabaseParametersAttr) {
		return nil
	}

	oldSet, newSet := d.GetChange(roleDatabaseParametersAttr)
	oldParams, err := roleDatabaseParameters(oldSet.(*schema.Set))
	if err != nil {
		return err
	}
	newParams, err := roleDatabaseParameters(newSet.(*schema.Set))
	if err != nil {
		return err
	}

	roleName := d.Get(roleNameAttr).(string)
	databases := make([]string, 0, len(oldParams)+len(newParams))
	for database := range oldParams {
		databases = append(databases, database)
	}
	for database := range newParams {
		if _, ok := oldParams[database]; !ok {
			databases = append(databases, database)
		}
	}
	sort.Strings(databases)

	for _, database := range databases {
		read := func() (map[string]any, error) { return readRoleDatabaseConfig(txn, roleName, database) }
		old, ok := oldParams[database]
		if !ok {
			// A database which enters the resource: the parameters which are
			// already set and not in the resource are reset.
			if old, err = read(); err != nil {
				return err
			}
		}
		// A database which is not in the resource anymore is not managed anymore: its parameters are reset.
		err := alterConfigParametersOn(
			txn,
			fmt.Sprintf("ROLE %s IN DATABASE %s", pq.QuoteIdentifier(roleName), pq.QuoteIdentifier(database)),
			fmt.Sprintf("role %s in database %s", roleName, database),
			read, old, newParams[database],
		)
		if err != nil {
			return err
		}
	}
	return nil
}

func getWO(d *schema.ResourceData, attribute string) (string, bool) {
	// Special case for write-only fields
	raw, diags := d.GetRawConfigAt(cty.GetAttrPath(attribute))
	if diags.HasError() || raw.IsNull() || !raw.Type().Equals(cty.String) {
		return "", false
	}
	if raw.AsString() == "" {
		return "", false
	}
	return raw.AsString(), true // return the value
}
