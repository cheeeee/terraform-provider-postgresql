package postgresql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAccPostgresqlSchema_Basic(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccPostgresqlSchemaConfig,
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test1", "foo"),
					resource.TestCheckResourceAttr("postgresql_role.role_all_without_grant", "name", "role_all_without_grant"),
					resource.TestCheckResourceAttr("postgresql_role.role_all_without_grant", "login", "true"),

					resource.TestCheckResourceAttr("postgresql_role.role_all_with_grant", "name", "role_all_with_grant"),

					resource.TestCheckResourceAttr("postgresql_schema.test1", "name", "foo"),

					resource.TestCheckResourceAttr("postgresql_schema.test2", "name", "bar"),
					resource.TestCheckResourceAttr("postgresql_schema.test2", "owner", "role_all_without_grant"),
					resource.TestCheckResourceAttr("postgresql_schema.test2", "if_not_exists", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test2", "policy.#", "1"),
					resource.TestCheckResourceAttr("postgresql_schema.test2", "policy.0.create", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test2", "policy.0.create_with_grant", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test2", "policy.0.usage", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test2", "policy.0.usage_with_grant", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test2", "policy.0.role", "role_all_without_grant"),

					resource.TestCheckResourceAttr("postgresql_schema.test3", "name", "baz"),
					resource.TestCheckResourceAttr("postgresql_schema.test3", "owner", "role_all_without_grant"),
					resource.TestCheckResourceAttr("postgresql_schema.test3", "if_not_exists", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test3", "policy.#", "2"),
					resource.TestCheckResourceAttr("postgresql_schema.test3", "policy.0.create_with_grant", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test3", "policy.0.usage_with_grant", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test3", "policy.0.role", "role_all_with_grant"),
					resource.TestCheckResourceAttr("postgresql_schema.test3", "policy.1.create", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test3", "policy.1.usage", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test3", "policy.1.role", "role_all_without_grant"),
				),
			},
		},
	})
}

func TestAccPostgresqlSchema_AddPolicy(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			// TODO: Need to check if removing policy is buggy
			// because non-superuser fails to drop a role
			testSuperuserPreCheck(t)
		},
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccPostgresqlSchemaGrant1,
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test4", "test4"),

					resource.TestCheckResourceAttr("postgresql_role.all_without_grant_stay", "name", "all_without_grant_stay"),
					resource.TestCheckResourceAttr("postgresql_role.all_without_grant_drop", "name", "all_without_grant_drop"),
					resource.TestCheckResourceAttr("postgresql_role.policy_compose", "name", "policy_compose"),
					resource.TestCheckResourceAttr("postgresql_role.policy_move", "name", "policy_move"),

					resource.TestCheckResourceAttr("postgresql_role.all_with_grantstay", "name", "all_with_grantstay"),
					resource.TestCheckResourceAttr("postgresql_role.all_with_grantdrop", "name", "all_with_grantdrop"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "name", "test4"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "owner", "all_without_grant_stay"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.#", "7"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.0.create", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.0.create_with_grant", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.0.role", "all_with_grantdrop"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.0.usage", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.0.usage_with_grant", "true"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.1.create", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.1.create_with_grant", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.1.role", "all_with_grantstay"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.1.usage", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.1.usage_with_grant", "true"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.2.create", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.2.create_with_grant", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.2.role", "policy_compose"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.2.usage", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.2.usage_with_grant", "true"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.3.create", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.3.create_with_grant", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.3.role", "all_without_grant_drop"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.3.usage", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.3.usage_with_grant", "false"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.4.create", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.4.create_with_grant", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.4.role", "all_without_grant_stay"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.4.usage", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.4.usage_with_grant", "false"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.5.create", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.5.create_with_grant", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.5.role", "policy_compose"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.5.usage", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.5.usage_with_grant", "false"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.6.create", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.6.create_with_grant", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.6.role", "policy_move"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.6.usage", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.6.usage_with_grant", "false"),
				),
			},
			{
				Config: testAccPostgresqlSchemaGrant2,
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test4", "test4"),
					resource.TestCheckResourceAttr("postgresql_role.all_without_grant_stay", "name", "all_without_grant_stay"),
					resource.TestCheckResourceAttr("postgresql_role.all_without_grant_drop", "name", "all_without_grant_drop"),
					resource.TestCheckResourceAttr("postgresql_role.policy_compose", "name", "policy_compose"),
					resource.TestCheckResourceAttr("postgresql_role.policy_move", "name", "policy_move"),

					resource.TestCheckResourceAttr("postgresql_role.all_with_grantstay", "name", "all_with_grantstay"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "name", "test4"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "owner", "all_without_grant_stay"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.#", "6"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.0.create", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.0.create_with_grant", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.0.role", "all_with_grantstay"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.0.usage", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.0.usage_with_grant", "true"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.1.create", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.1.create_with_grant", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.1.role", "policy_compose"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.1.usage", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.1.usage_with_grant", "true"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.2.create", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.2.create_with_grant", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.2.role", "policy_move"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.2.usage", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.2.usage_with_grant", "true"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.3.create", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.3.create_with_grant", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.3.role", "all_without_grant_stay"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.3.usage", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.3.usage_with_grant", "false"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.4.create", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.4.create_with_grant", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.4.role", "policy_compose"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.4.usage", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.4.usage_with_grant", "false"),

					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.5.create", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.5.create_with_grant", "false"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.5.role", "policy_new"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.5.usage", "true"),
					resource.TestCheckResourceAttr("postgresql_schema.test4", "policy.5.usage_with_grant", "false"),
				),
			},
		},
	})
}

func TestAccPostgresqlSchema_Database(t *testing.T) {
	skipIfNotAcc(t)

	dbSuffix, teardown := setupTestDatabase(t, true, true)
	defer teardown()

	dbName, _ := getTestDBNames(dbSuffix)

	testAccPostgresqlSchemaDatabaseConfig := fmt.Sprintf(`
	resource "postgresql_schema" "test_database" {
		name     = "test_database"
		database = "%s"
	}
	`, dbName)

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccPostgresqlSchemaDatabaseConfig,
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test_database", "test_database"),
					resource.TestCheckResourceAttr(
						"postgresql_schema.test_database", "name", "test_database"),
					resource.TestCheckResourceAttr(
						"postgresql_schema.test_database", "database", dbName),
				),
			},
		},
	})
}

func TestAccPostgresqlSchema_DropCascade(t *testing.T) {
	skipIfNotAcc(t)

	dbSuffix, teardown := setupTestDatabase(t, true, true)
	defer teardown()

	dbName, _ := getTestDBNames(dbSuffix)

	var testAccPostgresqlSchemaConfig = fmt.Sprintf(`
resource "postgresql_schema" "test_cascade" {
  name = "foo"
  database = "%s"
  drop_cascade = true
}
`, dbName)
	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccPostgresqlSchemaConfig,
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test_cascade", "foo"),
					resource.TestCheckResourceAttr("postgresql_schema.test_cascade", "name", "foo"),

					// This will create a table in the schema to check if the drop will work thanks to the cascade
					testAccCreateSchemaTable(dbName, "foo"),
				),
			},
		},
	})
}

func TestAccPostgresqlSchema_AlreadyExists(t *testing.T) {
	skipIfNotAcc(t)

	dbSuffix, teardown := setupTestDatabase(t, true, true)
	defer teardown()

	dbName, roleName := getTestDBNames(dbSuffix)

	// Test to create the schema 'public' that already exists
	// to assert it does not fail.
	var testAccPostgresqlSchemaConfig = fmt.Sprintf(`
resource "postgresql_schema" "public" {
  name = "public"
  database = "%s"
  owner = "%s"
}
`, dbName, roleName)
	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccPostgresqlSchemaConfig,
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.public", "public"),
					testAccCheckSchemaOwner(dbName, "public", roleName),
				),
			},
		},
	})
}

func TestAccPostgresqlSchema_Rename(t *testing.T) {
	skipIfNotAcc(t)

	dbSuffix, teardown := setupTestDatabase(t, true, true)
	defer teardown()

	dbName, _ := getTestDBNames(dbSuffix)
	config := getTestConfig(t)

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccPostgresqlSchemaNameConfig(dbName, "tf_rename_before"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test", "tf_rename_before"),
				),
			},
			{
				Config: testAccPostgresqlSchemaNameConfig(dbName, "tf_rename_after"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test", "tf_rename_after"),
					testAccCheckPostgresqlSchemaNotExists(dbName, "tf_rename_before"),
				),
			},
			{
				ResourceName:      "postgresql_schema.test",
				ImportState:       true,
				ImportStateId:     fmt.Sprintf("%s.tf_rename_after", dbName),
				ImportStateVerify: true,
				// These arguments are not stored in the catalogs, so they are not read back.
				ImportStateVerifyIgnore: []string{"if_not_exists", "drop_cascade"},
			},
			{
				// The schema is renamed outside of Terraform: the next plan must not be empty.
				PreConfig: func() {
					dbExecute(t, config.connStr(dbName), "ALTER SCHEMA tf_rename_after RENAME TO tf_rename_outside")
				},
				Config:             testAccPostgresqlSchemaNameConfig(dbName, "tf_rename_after"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				PreConfig: func() {
					dbExecute(t, config.connStr(dbName), "ALTER SCHEMA tf_rename_outside RENAME TO tf_rename_after")
				},
				Config: testAccPostgresqlSchemaNameConfig(dbName, "tf_rename_after"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test", "tf_rename_after"),
				),
			},
		},
	})
}

func TestAccPostgresqlSchema_UpdateOwner(t *testing.T) {
	skipIfNotAcc(t)

	dbSuffix, teardown := setupTestDatabase(t, true, true)
	defer teardown()

	dbName, roleName := getTestDBNames(dbSuffix)
	newOwner := roleName + "_new"
	config := getTestConfig(t)

	// Registered after setupTestDatabase, so that it runs before the teardown of the database.
	defer createTestRole(t, newOwner)()

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccPostgresqlSchemaOwnerConfig(dbName, roleName),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test", "tf_owner"),
					testAccCheckSchemaOwner(dbName, "tf_owner", roleName),
				),
			},
			{
				// Changing the owner of an existing schema is an ALTER SCHEMA ... OWNER TO on update.
				Config: testAccPostgresqlSchemaOwnerConfig(dbName, newOwner),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test", "tf_owner"),
					testAccCheckSchemaOwner(dbName, "tf_owner", newOwner),
				),
			},
			{
				ResourceName:      "postgresql_schema.test",
				ImportState:       true,
				ImportStateId:     fmt.Sprintf("%s.tf_owner", dbName),
				ImportStateVerify: true,
				// These arguments are not stored in the catalogs, so they are not read back.
				ImportStateVerifyIgnore: []string{"if_not_exists", "drop_cascade"},
			},
			{
				// The owner is changed outside of Terraform: the next plan must not be empty.
				PreConfig: func() {
					// The schema is owned by newOwner: the connected user needs to be a member of both roles.
					dbExecute(t, config.connStr(dbName), fmt.Sprintf(
						"GRANT %[1]s, %[2]s TO CURRENT_USER; ALTER SCHEMA tf_owner OWNER TO %[2]s",
						newOwner, roleName,
					))
				},
				Config:             testAccPostgresqlSchemaOwnerConfig(dbName, newOwner),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccPostgresqlSchemaOwnerConfig(dbName, newOwner),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSchemaOwner(dbName, "tf_owner", newOwner),
				),
			},
		},
	})
}

func TestAccPostgresqlSchema_AdoptExisting(t *testing.T) {
	skipIfNotAcc(t)

	dbSuffix, teardown := setupTestDatabase(t, true, true)
	defer teardown()

	dbName, roleName := getTestDBNames(dbSuffix)

	// dev_schema already exists in the database (see setupTestDatabase): with
	// if_not_exists (the default), the resource adopts it and sets its owner.
	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "postgresql_schema" "test_adopt" {
  name     = "dev_schema"
  database = "%s"
  owner    = "%s"
}
`, dbName, roleName),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test_adopt", "dev_schema"),
					testAccCheckSchemaOwner(dbName, "dev_schema", roleName),
				),
			},
		},
	})
}

func TestAccPostgresqlSchema_DropRestrict(t *testing.T) {
	skipIfNotAcc(t)

	dbSuffix, teardown := setupTestDatabase(t, true, true)
	defer teardown()

	dbName, _ := getTestDBNames(dbSuffix)
	config := getTestConfig(t)

	// Without drop_cascade, the schema is dropped with RESTRICT: a non-empty schema is refused.
	withSchema := fmt.Sprintf(`
resource "postgresql_schema" "test_restrict" {
  name     = "tf_restrict"
  database = "%s"
}
`, dbName)
	withoutSchema := `
resource "postgresql_role" "placeholder" {
  name = "tf_restrict_placeholder"
}
`

	resource.Test(t, resource.TestCase{
		PreCheck:  func() { testAccPreCheck(t) },
		Providers: testAccProviders,
		Steps: []resource.TestStep{
			{
				Config: withSchema,
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test_restrict", "tf_restrict"),
					// Creates a table in the schema: the schema is no longer empty.
					testAccCreateSchemaTable(dbName, "tf_restrict"),
				),
			},
			{
				Config:      withoutSchema,
				ExpectError: regexp.MustCompile(`cannot drop schema tf_restrict because other objects depend on it`),
			},
			{
				// Once the table is gone, the schema can be dropped.
				PreConfig: func() {
					dbExecute(t, config.connStr(dbName), "DROP TABLE tf_restrict.test_table")
				},
				Config: withoutSchema,
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaNotExists(dbName, "tf_restrict"),
				),
			},
		},
	})
}

func TestAccPostgresqlSchema_PolicyGrantOption(t *testing.T) {
	skipIfNotAcc(t)

	dbSuffix, teardown := setupTestDatabase(t, true, true)
	defer teardown()

	dbName, roleName := getTestDBNames(dbSuffix)
	otherRole := roleName + "_other"
	defer createTestRole(t, otherRole)()

	// Each policy is checked in the catalog (nspacl): a privilege is either absent,
	// granted, or granted WITH GRANT OPTION.
	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccPostgresqlSchemaPolicyConfig(dbName, roleName, "usage = true"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSchemaPrivilege(dbName, "tf_policy", roleName, "USAGE", "granted"),
					testAccCheckSchemaPrivilege(dbName, "tf_policy", roleName, "CREATE", "absent"),
				),
			},
			{
				Config: testAccPostgresqlSchemaPolicyConfig(dbName, roleName, "usage_with_grant = true"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSchemaPrivilege(dbName, "tf_policy", roleName, "USAGE", "grantable"),
					testAccCheckSchemaPrivilege(dbName, "tf_policy", roleName, "CREATE", "absent"),
				),
			},
			{
				Config: testAccPostgresqlSchemaPolicyConfig(dbName, roleName, "create_with_grant = true"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSchemaPrivilege(dbName, "tf_policy", roleName, "USAGE", "absent"),
					testAccCheckSchemaPrivilege(dbName, "tf_policy", roleName, "CREATE", "grantable"),
				),
			},
			{
				// The policy of roleName is dropped: all its privileges are revoked.
				Config: fmt.Sprintf(`
resource "postgresql_schema" "test_policy" {
  name     = "tf_policy"
  database = "%s"

  policy {
    usage = true
    role  = "%s"
  }
}
`, dbName, otherRole),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSchemaPrivilege(dbName, "tf_policy", roleName, "USAGE", "absent"),
					testAccCheckSchemaPrivilege(dbName, "tf_policy", roleName, "CREATE", "absent"),
					testAccCheckSchemaPrivilege(dbName, "tf_policy", otherRole, "USAGE", "granted"),
				),
			},
			{
				// More policies than before
				Config: testAccPostgresqlSchemaPoliciesConfig(dbName, `
  policy {
    usage = true
    role  = "`+otherRole+`"
  }
  policy {
    create = true
    role  = "`+roleName+`"
  }`),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSchemaPrivilege(dbName, "tf_policy", otherRole, "USAGE", "granted"),
					testAccCheckSchemaPrivilege(dbName, "tf_policy", otherRole, "CREATE", "absent"),
					testAccCheckSchemaPrivilege(dbName, "tf_policy", roleName, "CREATE", "granted"),
				),
			},
			{
				// The privileges of a role are in two blocks now
				Config: testAccPostgresqlSchemaPoliciesConfig(dbName, `
  policy {
    usage = true
    role  = "`+otherRole+`"
  }
  policy {
    create = true
    role  = "`+otherRole+`"
  }
  policy {
    create = true
    role  = "`+roleName+`"
  }`),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSchemaPrivilege(dbName, "tf_policy", otherRole, "USAGE", "granted"),
					testAccCheckSchemaPrivilege(dbName, "tf_policy", otherRole, "CREATE", "granted"),
					testAccCheckSchemaPrivilege(dbName, "tf_policy", roleName, "CREATE", "granted"),
				),
			},
			{
				// The same privileges in one block: nothing is revoked nor granted again, which would move
				// the roles behind PUBLIC in the ACL of the schema
				PreConfig: func() {
					config := getTestConfig(t)
					dbExecute(t, config.connStr(dbName), "GRANT USAGE ON SCHEMA tf_policy TO PUBLIC")
				},
				Config: testAccPostgresqlSchemaPoliciesConfig(dbName, `
  policy {
    usage = true
    create = true
    role  = "`+otherRole+`"
  }
  policy {
    create = true
    role  = "`+roleName+`"
  }`),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSchemaPrivilege(dbName, "tf_policy", otherRole, "USAGE", "granted"),
					testAccCheckSchemaPrivilege(dbName, "tf_policy", otherRole, "CREATE", "granted"),
					testAccCheckSchemaPrivilege(dbName, "tf_policy", "", "USAGE", "granted"),
					testAccCheckSchemaLastGrantee(dbName, "tf_policy", "PUBLIC"),
				),
			},
		},
	})
}

func testAccPostgresqlSchemaPoliciesConfig(database, blocks string) string {
	return fmt.Sprintf(`
resource "postgresql_schema" "test_policy" {
  name     = "tf_policy"
  database = "%s"
%s
}
`, database, blocks)
}

// testAccCheckSchemaLastGrantee checks that the last item of the ACL of the schema is the one of the grantee
// (PUBLIC for the empty role): the items are in the order of the statements which gave the privileges.
func testAccCheckSchemaLastGrantee(database, schemaName, expected string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client := testAccProvider.Meta().(*Client).config.NewClient(database)
		db, err := client.Connect()
		if err != nil {
			return err
		}

		var last string
		if err := db.QueryRow(`SELECT COALESCE(NULLIF(split_part(a::text, '=', 1), ''), 'PUBLIC')
  FROM pg_catalog.pg_namespace n, unnest(n.nspacl) WITH ORDINALITY AS t(a, i)
  WHERE n.nspname = $1 ORDER BY i DESC LIMIT 1`, schemaName).Scan(&last); err != nil {
			return fmt.Errorf("error reading the ACL of schema %s: %w", schemaName, err)
		}
		if last != expected {
			return fmt.Errorf("the last grantee of the ACL of schema %s is %s, expected %s", schemaName, last, expected)
		}
		return nil
	}
}

func TestAccPostgresqlSchema_IfNotExistsFalse(t *testing.T) {
	skipIfNotAcc(t)

	dbSuffix, teardown := setupTestDatabase(t, true, true)
	defer teardown()

	dbName, roleName := getTestDBNames(dbSuffix)

	config := func(ifNotExists string) string {
		return fmt.Sprintf(`
resource "postgresql_schema" "test_exists" {
  name          = "dev_schema"
  database      = "%s"
  owner         = "%s"
  if_not_exists = %s
}
`, dbName, roleName, ifNotExists)
	}

	// dev_schema already exists in the database (see setupTestDatabase).
	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config:      config("false"),
				ExpectError: regexp.MustCompile(`schema "dev_schema" already exists`),
			},
			{
				Config: config("true"),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test_exists", "dev_schema"),
					testAccCheckSchemaOwner(dbName, "dev_schema", roleName),
				),
			},
		},
	})
}

type schemaDriftCase struct {
	name     string
	role     string // "" is PUBLIC
	flag     string // the policy attribute set by the configuration
	priv     string
	expected string // state of the privilege after the apply
	drift    func(schema, grantee string) string
}

func TestAccPostgresqlSchema_PolicyDrift(t *testing.T) {
	skipIfNotAcc(t)

	flags := []schemaDriftCase{
		{flag: "create", priv: "CREATE", expected: "granted", drift: func(s, g string) string { return fmt.Sprintf("REVOKE CREATE ON SCHEMA %s FROM %s", s, g) }},
		{flag: "usage", priv: "USAGE", expected: "granted", drift: func(s, g string) string { return fmt.Sprintf("REVOKE USAGE ON SCHEMA %s FROM %s", s, g) }},
		{flag: "create_with_grant", priv: "CREATE", expected: "grantable", drift: func(s, g string) string {
			return fmt.Sprintf("REVOKE GRANT OPTION FOR CREATE ON SCHEMA %s FROM %s", s, g)
		}},
		{flag: "usage_with_grant", priv: "USAGE", expected: "grantable", drift: func(s, g string) string {
			return fmt.Sprintf("REVOKE GRANT OPTION FOR USAGE ON SCHEMA %s FROM %s", s, g)
		}},
	}

	for _, who := range []string{"role", "public"} {
		for _, c := range flags {
			// PostgreSQL refuses grant options on PUBLIC.
			if who == "public" && strings.HasSuffix(c.flag, "_with_grant") {
				continue
			}
			c.name = who + "_" + c.flag
			if who == "role" {
				c.role = "role"
			}
			t.Run(c.name, func(t *testing.T) { testAccSchemaPolicyDrift(t, c) })
		}
	}
}

func testAccSchemaPolicyDrift(t *testing.T, c schemaDriftCase) {
	dbSuffix, teardown := setupTestDatabase(t, true, true)
	defer teardown()

	dbName, roleName := getTestDBNames(dbSuffix)

	grantee, role := "PUBLIC", ""
	if c.role != "" {
		grantee, role = pq.QuoteIdentifier(roleName), roleName
	}
	testConfig := getTestConfig(t)
	dsn := testConfig.connStr(dbName)

	// An extra privilege (the other one than the declared one) granted outside of
	// Terraform is drift too.
	otherPriv := "CREATE"
	if c.priv == "CREATE" {
		otherPriv = "USAGE"
	}

	// The owner is the connected user, which is not the declared role.
	config := fmt.Sprintf(`
resource "postgresql_schema" "test_drift" {
  name     = "tf_drift"
  database = "%s"

  policy {
    %s = true
    role = "%s"
  }
}
`, dbName, c.flag, role)

	declared := func(s *terraform.State) error {
		return testAccCheckSchemaPrivilege(dbName, "tf_drift", role, c.priv, c.expected)(s)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  declared,
			},
			{
				// The declared privilege is revoked outside of Terraform.
				PreConfig: func() {
					dbExecute(t, dsn, c.drift("tf_drift", grantee))
				},
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: config,
				Check:  declared,
			},
			{
				// A privilege which is not declared is granted outside of Terraform.
				PreConfig: func() {
					dbExecute(t, dsn, fmt.Sprintf("GRANT %s ON SCHEMA tf_drift TO %s", otherPriv, grantee))
				},
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: config,
				Check: resource.ComposeTestCheckFunc(
					declared,
					testAccCheckSchemaPrivilege(dbName, "tf_drift", role, otherPriv, "absent"),
				),
			},
		},
	})
}

func TestAccPostgresqlSchema_PolicyUndeclaredRole(t *testing.T) {
	skipIfNotAcc(t)

	dbSuffix, teardown := setupTestDatabase(t, true, true)
	defer teardown()

	dbName, roleName := getTestDBNames(dbSuffix)
	testConfig := getTestConfig(t)
	// The owner is the connected user: it can grant on the schema.
	ownerName := testConfig.Username
	declaredRole := roleName + "_declared"
	defer createTestRole(t, declaredRole)()
	undeclaredRole := roleName + "_undeclared"
	defer createTestRole(t, undeclaredRole)()
	dsn := testConfig.connStr(dbName)

	// The owner is declared with a partial policy: its other privileges are implicit.
	config := fmt.Sprintf(`
resource "postgresql_schema" "test_undeclared" {
  name     = "tf_undeclared"
  database = "%[1]s"

  policy {
    usage = true
    role  = "%[2]s"
  }

  policy {
    usage = true
    role  = "%[3]s"
  }
}
`, dbName, declaredRole, ownerName)

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				// Privileges of roles which have no policy block (as postgresql_grant gives).
				PreConfig: func() {
					dbExecute(t, dsn, fmt.Sprintf("GRANT CREATE, USAGE ON SCHEMA tf_undeclared TO %s WITH GRANT OPTION", pq.QuoteIdentifier(undeclaredRole)))
					dbExecute(t, dsn, "GRANT USAGE ON SCHEMA tf_undeclared TO PUBLIC")
				},
				Config:   config,
				PlanOnly: true,
			},
			{
				Config: config,
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSchemaPrivilege(dbName, "tf_undeclared", undeclaredRole, "CREATE", "grantable"),
					testAccCheckSchemaPrivilege(dbName, "tf_undeclared", "", "USAGE", "granted"),
					testAccCheckSchemaPrivilege(dbName, "tf_undeclared", declaredRole, "USAGE", "granted"),
				),
			},
		},
	})
}

func TestAccPostgresqlSchema_PolicyDropPublic(t *testing.T) {
	skipIfNotAcc(t)

	dbSuffix, teardown := setupTestDatabase(t, true, true)
	defer teardown()

	dbName, roleName := getTestDBNames(dbSuffix)

	// A policy removed from the configuration is revoked, PUBLIC included.
	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "postgresql_schema" "test_public" {
  name     = "tf_public"
  database = "%s"

  policy {
    usage = true
  }

  policy {
    usage = true
    role  = "%s"
  }
}
`, dbName, roleName),
				Check: testAccCheckSchemaPrivilege(dbName, "tf_public", "", "USAGE", "granted"),
			},
			{
				Config: fmt.Sprintf(`
resource "postgresql_schema" "test_public" {
  name     = "tf_public"
  database = "%s"

  policy {
    usage = true
    role  = "%s"
  }
}
`, dbName, roleName),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSchemaPrivilege(dbName, "tf_public", "", "USAGE", "absent"),
					testAccCheckSchemaPrivilege(dbName, "tf_public", roleName, "USAGE", "granted"),
				),
			},
		},
	})
}

func TestAccPostgresqlSchema_Import(t *testing.T) {
	skipIfNotAcc(t)

	dbSuffix, teardown := setupTestDatabase(t, true, true)
	defer teardown()

	dbName, roleName := getTestDBNames(dbSuffix)

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccPostgresqlSchemaPolicyConfig(dbName, roleName, "usage_with_grant = true"),
			},
			{
				ResourceName:      "postgresql_schema.test_policy",
				ImportState:       true,
				ImportStateVerify: true,
				// The policy is only read for the roles which have a policy block
				// in the state, and the two flags have no catalog equivalent.
				ImportStateVerifyIgnore: []string{schemaPolicyAttr, schemaIfNotExists, schemaDropCascade},
			},
		},
	})
}

// TestAccPostgresqlSchema_DatabaseOwnerRole manages a schema owned by pg_database_owner in a
// database which belongs to another role than the connected user (cyrilgdn#677). A user which
// is not a superuser (switch_rds.sh) cannot be granted pg_database_owner, which has no explicit
// members: it is granted the owner of the database, the implicit member of pg_database_owner.
func TestAccPostgresqlSchema_DatabaseOwnerRole(t *testing.T) {
	skipIfNotAcc(t)
	if version := testServerVersionNum(t); version < 140000 {
		t.Skipf("pg_database_owner exists since PostgreSQL 14, not in %d", version)
	}

	dbSuffix, teardown := setupTestDatabase(t, true, true)
	defer teardown()

	dbName, roleName := getTestDBNames(dbSuffix)
	otherOwner := roleName + "_owner"
	grantee := roleName + "_grantee"
	config := getTestConfig(t)

	// Registered after setupTestDatabase, so that they run before the teardown of the database.
	defer createTestRole(t, otherOwner)()
	defer createTestRole(t, grantee)()

	// The database belongs to roleName during the test, then to the connected user again,
	// who drops it in the teardown.
	setDatabaseOwner := func(owner string) {
		dbExecute(t, config.connStr("postgres"), fmt.Sprintf(
			"GRANT %[1]s TO CURRENT_USER; ALTER DATABASE %[2]s OWNER TO %[3]s; REVOKE %[1]s FROM CURRENT_USER",
			roleName, dbName, owner,
		))
	}
	setDatabaseOwner(roleName)
	defer setDatabaseOwner("CURRENT_USER")

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		Providers:    testAccProviders,
		CheckDestroy: testAccCheckPostgresqlSchemaDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccPostgresqlSchemaDatabaseOwnerRoleConfig(dbName, "tf_db_owner", "pg_database_owner", "usage = true", grantee),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test", "tf_db_owner"),
					resource.TestCheckResourceAttr("postgresql_schema.test", "owner", "pg_database_owner"),
					testAccCheckSchemaOwner(dbName, "tf_db_owner", "pg_database_owner"),
					testAccCheckSchemaPrivilege(dbName, "tf_db_owner", grantee, "USAGE", "granted"),
					testAccCheckSchemaPrivilege(dbName, "tf_db_owner", grantee, "CREATE", "absent"),
					// An existing schema is adopted and given to pg_database_owner
					testAccCheckSchemaOwner(dbName, "dev_schema", "pg_database_owner"),
					testAccCheckRoleNotUsable(roleName),
				),
			},
			{
				ResourceName:      "postgresql_schema.test",
				ImportState:       true,
				ImportStateId:     fmt.Sprintf("%s.tf_db_owner", dbName),
				ImportStateVerify: true,
				// The policy is only read for the roles which have a policy block
				// in the state, and the two flags have no catalog equivalent.
				ImportStateVerifyIgnore: []string{schemaPolicyAttr, schemaIfNotExists, schemaDropCascade},
			},
			{
				Config: testAccPostgresqlSchemaDatabaseOwnerRoleConfig(dbName, "tf_db_owner", "pg_database_owner", "usage_with_grant = true\n    create = true", grantee),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSchemaPrivilege(dbName, "tf_db_owner", grantee, "USAGE", "grantable"),
					testAccCheckSchemaPrivilege(dbName, "tf_db_owner", grantee, "CREATE", "granted"),
					testAccCheckRoleNotUsable(roleName),
				),
			},
			{
				Config: testAccPostgresqlSchemaDatabaseOwnerRoleConfig(dbName, "tf_db_owner", otherOwner, "usage_with_grant = true\n    create = true", grantee),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSchemaOwner(dbName, "tf_db_owner", otherOwner),
					testAccCheckRoleNotUsable(roleName),
				),
			},
			{
				// The owner and the policy change in the same update
				Config: testAccPostgresqlSchemaDatabaseOwnerRoleConfig(dbName, "tf_db_owner", "pg_database_owner", "usage = true", grantee),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckSchemaOwner(dbName, "tf_db_owner", "pg_database_owner"),
					testAccCheckSchemaPrivilege(dbName, "tf_db_owner", grantee, "USAGE", "granted"),
					testAccCheckSchemaPrivilege(dbName, "tf_db_owner", grantee, "CREATE", "absent"),
					testAccCheckRoleNotUsable(roleName),
				),
			},
			{
				Config: testAccPostgresqlSchemaDatabaseOwnerRoleConfig(dbName, "tf_db_owner_renamed", "pg_database_owner", "usage = true", grantee),
				Check: resource.ComposeTestCheckFunc(
					testAccCheckPostgresqlSchemaExists("postgresql_schema.test", "tf_db_owner_renamed"),
					testAccCheckPostgresqlSchemaNotExists(dbName, "tf_db_owner"),
					testAccCheckSchemaOwner(dbName, "tf_db_owner_renamed", "pg_database_owner"),
					testAccCheckRoleNotUsable(roleName),
				),
			},
		},
	})
}

func testAccPostgresqlSchemaDatabaseOwnerRoleConfig(database, schemaName, owner, policy, role string) string {
	return fmt.Sprintf(`
resource "postgresql_schema" "test" {
  name     = "%[2]s"
  database = "%[1]s"
  owner    = "%[3]s"

  policy {
    %[4]s
    role = "%[5]s"
  }
}

# dev_schema already exists (see setupTestDatabase)
resource "postgresql_schema" "adopted" {
  name     = "dev_schema"
  database = "%[1]s"
  owner    = "pg_database_owner"
}
`, database, schemaName, owner, policy, role)
}

// testAccCheckRoleNotUsable checks that the connected user does not have the privileges of the
// role (unless it is a superuser): the roles granted to it for an operation are revoked after it.
func testAccCheckRoleNotUsable(role string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		db, err := testAccProvider.Meta().(*Client).Connect()
		if err != nil {
			return err
		}

		var superuser, usable bool
		if err := db.QueryRow(
			"SELECT rolsuper, pg_has_role(current_user, $1, 'USAGE') FROM pg_roles WHERE rolname = current_user", role,
		).Scan(&superuser, &usable); err != nil {
			return fmt.Errorf("could not check the membership of the connected user in %s: %w", role, err)
		}
		if usable && !superuser {
			return fmt.Errorf("the connected user still has the privileges of %s", role)
		}
		return nil
	}
}

// TestSchemaRolesToGrant checks, without a server, the roles granted to act as the owners
// of a schema: pg_database_owner is replaced by the owner of the database, each role is
// granted once and an empty owner is not granted.
func TestSchemaRolesToGrant(t *testing.T) {
	for _, test := range []struct {
		name   string
		owners []string
		want   []string
	}{
		{"no owner", nil, nil},
		{"empty owner", []string{""}, nil},
		{"one owner", []string{"app"}, []string{"app"}},
		{"each role once, in order", []string{"app", "other", "app"}, []string{"app", "other"}},
		{"pg_database_owner", []string{"pg_database_owner"}, []string{"db_owner"}},
		// Create: the owner of the database, then the owner of the schema
		{"owner of the database and pg_database_owner", []string{"db_owner", "pg_database_owner"}, []string{"db_owner"}},
		// Update: the new owner, then the old one (the same one for a rename)
		{"owner changed from pg_database_owner", []string{"app", "pg_database_owner"}, []string{"app", "db_owner"}},
		{"owner changed to pg_database_owner", []string{"pg_database_owner", "app"}, []string{"db_owner", "app"}},
		{"renamed", []string{"pg_database_owner", "pg_database_owner"}, []string{"db_owner"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := sql.OpenDB(fakeDatabaseOwner{owner: "db_owner"})
			defer closeDB(t, db)

			roles, err := schemaRolesToGrant(db, test.owners...)
			require.NoError(t, err)
			assert.Equal(t, test.want, roles)
		})
	}

	t.Run("owner of the database not found", func(t *testing.T) {
		db := sql.OpenDB(fakeDatabaseOwner{})
		defer closeDB(t, db)

		_, err := schemaRolesToGrant(db, "app", "pg_database_owner")
		assert.ErrorContains(t, err, "could not find database")
	})
}

// fakeDatabaseOwner is a database/sql connector without a server, which only answers the
// query of getDatabaseOwner for the current database: with owner, or no row if it is empty.
type fakeDatabaseOwner struct{ owner string }

func (f fakeDatabaseOwner) Connect(context.Context) (driver.Conn, error) { return f, nil }
func (f fakeDatabaseOwner) Driver() driver.Driver                        { return f }
func (f fakeDatabaseOwner) Open(string) (driver.Conn, error)             { return f, nil }
func (f fakeDatabaseOwner) Close() error                                 { return nil }
func (f fakeDatabaseOwner) Begin() (driver.Tx, error)                    { return nil, errors.ErrUnsupported }
func (f fakeDatabaseOwner) Prepare(string) (driver.Stmt, error)          { return nil, errors.ErrUnsupported }

func (f fakeDatabaseOwner) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if !strings.Contains(query, "datname = current_database()") {
		return nil, fmt.Errorf("fakeDatabaseOwner: unexpected query %s", query)
	}
	rows := &fakeDatabaseOwnerRows{}
	if f.owner != "" {
		rows.owners = []string{f.owner}
	}
	return rows, nil
}

type fakeDatabaseOwnerRows struct{ owners []string }

func (r *fakeDatabaseOwnerRows) Columns() []string { return []string{"rolname"} }
func (r *fakeDatabaseOwnerRows) Close() error      { return nil }
func (r *fakeDatabaseOwnerRows) Next(dest []driver.Value) error {
	if len(r.owners) == 0 {
		return io.EOF
	}
	dest[0], r.owners = r.owners[0], r.owners[1:]
	return nil
}

func testAccPostgresqlSchemaPolicyConfig(database, roleName, policy string) string {
	return fmt.Sprintf(`
resource "postgresql_schema" "test_policy" {
  name     = "tf_policy"
  database = "%s"

  policy {
    %s
    role = "%s"
  }
}
`, database, policy, roleName)
}

// testAccCheckSchemaPrivilege checks in the catalog (nspacl) the state of a privilege
// of the role on the schema: "absent", "granted" or "grantable" (WITH GRANT OPTION).
func testAccCheckSchemaPrivilege(database, schemaName, role, privilege, expected string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client := testAccProvider.Meta().(*Client).config.NewClient(database)
		db, err := client.Connect()
		if err != nil {
			return err
		}

		query := `SELECT a.is_grantable
  FROM pg_catalog.pg_namespace n
  CROSS JOIN LATERAL pg_catalog.aclexplode(n.nspacl) a
  LEFT JOIN pg_catalog.pg_roles r ON r.oid = a.grantee
  WHERE n.nspname = $1 AND COALESCE(r.rolname, '') = $2 AND a.privilege_type = $3`

		actual := "absent"
		var grantable bool
		switch err := db.QueryRow(query, schemaName, role, privilege).Scan(&grantable); {
		case err == sql.ErrNoRows:
		case err != nil:
			return fmt.Errorf("error reading privilege %s of schema %s: %w", privilege, schemaName, err)
		case grantable:
			actual = "grantable"
		default:
			actual = "granted"
		}

		if actual != expected {
			return fmt.Errorf("expected %s on schema %s for role %s to be %s; got %s", privilege, schemaName, role, expected, actual)
		}

		return nil
	}
}

// testAccCheckPostgresqlSchemaNotExists checks in the catalog that the schema is absent.
func testAccCheckPostgresqlSchemaNotExists(database, schemaName string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client := testAccProvider.Meta().(*Client)
		txn, err := startTransaction(client, database)
		if err != nil {
			return err
		}
		defer deferredRollback(txn)

		exists, err := checkSchemaExists(txn, schemaName)
		if err != nil {
			return fmt.Errorf("error checking schema %s", err)
		}

		if exists {
			return fmt.Errorf("Schema %s still exists", schemaName)
		}

		return nil
	}
}

func testAccPostgresqlSchemaNameConfig(database, schemaName string) string {
	return fmt.Sprintf(`
resource "postgresql_schema" "test" {
  name     = "%s"
  database = "%s"
}
`, schemaName, database)
}

func testAccPostgresqlSchemaOwnerConfig(database, owner string) string {
	return fmt.Sprintf(`
resource "postgresql_schema" "test" {
  name     = "tf_owner"
  database = "%s"
  owner    = "%s"
}
`, database, owner)
}

func testAccCheckPostgresqlSchemaDestroy(s *terraform.State) error {
	client := testAccProvider.Meta().(*Client)

	for _, rs := range s.RootModule().Resources {
		if rs.Type != "postgresql_schema" {
			continue
		}

		database, ok := rs.Primary.Attributes[schemaDatabaseAttr]
		if !ok {
			return fmt.Errorf("No Attribute for database is set")
		}

		txn, err := startTransaction(client, database)
		if err != nil {
			return err
		}
		defer deferredRollback(txn)

		schemaName := rs.Primary.Attributes[schemaNameAttr]
		exists, err := checkSchemaExists(txn, schemaName)

		if err != nil {
			return fmt.Errorf("error checking schema %s", err)
		}

		if exists {
			return fmt.Errorf("schema %s still exists in database %s after destroy", schemaName, database)
		}
	}

	return nil
}

func testAccCheckPostgresqlSchemaExists(n string, schemaName string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("Resource not found: %s", n)
		}

		if rs.Primary.ID == "" {
			return fmt.Errorf("No ID is set")
		}

		database, ok := rs.Primary.Attributes[schemaDatabaseAttr]
		if !ok {
			return fmt.Errorf("No Attribute for database is set")
		}

		actualSchemaName := rs.Primary.Attributes["name"]
		if actualSchemaName != schemaName {
			return fmt.Errorf("Wrong value for schema name expected %s got %s", schemaName, actualSchemaName)
		}

		client := testAccProvider.Meta().(*Client)
		txn, err := startTransaction(client, database)
		if err != nil {
			return err
		}
		defer deferredRollback(txn)

		exists, err := checkSchemaExists(txn, schemaName)

		if err != nil {
			return fmt.Errorf("error checking schema %s", err)
		}

		if !exists {
			return fmt.Errorf("Schema not found")
		}

		return nil
	}
}

func checkSchemaExists(txn *sql.Tx, schemaName string) (bool, error) {
	var _rez bool
	err := txn.QueryRow("SELECT TRUE FROM pg_catalog.pg_namespace WHERE nspname=$1", schemaName).Scan(&_rez)
	switch {
	case err == sql.ErrNoRows:
		return false, nil
	case err != nil:
		return false, fmt.Errorf("error reading info about schema: %w", err)
	}

	return true, nil
}

func testAccCreateSchemaTable(database, schemaName string) resource.TestCheckFunc {
	return func(s *terraform.State) error {

		client := testAccProvider.Meta().(*Client).config.NewClient(database)
		db, err := client.Connect()
		if err != nil {
			return err
		}

		if _, err = db.Exec(fmt.Sprintf("CREATE TABLE %s.test_table (id serial)", schemaName)); err != nil {
			return fmt.Errorf("could not create test table in schema %s: %s", schemaName, err)
		}

		return nil
	}
}

func testAccCheckSchemaOwner(database, schemaName, expectedOwner string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client := testAccProvider.Meta().(*Client).config.NewClient(database)
		db, err := client.Connect()
		if err != nil {
			return err
		}

		var owner string

		query := "SELECT pg_catalog.pg_get_userbyid(n.nspowner)  FROM pg_catalog.pg_namespace n WHERE n.nspname=$1"
		switch err := db.QueryRow(query, schemaName).Scan(&owner); {
		case err == sql.ErrNoRows:
			return fmt.Errorf("could not find schema %s while checking owner", schemaName)
		case err != nil:
			return fmt.Errorf("error reading owner of schema %s: %w", schemaName, err)
		}

		if owner != expectedOwner {
			return fmt.Errorf("expected owner of schema %s to be %s; got %s", schemaName, expectedOwner, owner)
		}

		return nil
	}
}

const testAccPostgresqlSchemaConfig = `
resource "postgresql_role" "role_all_without_grant" {
  name = "role_all_without_grant"
  login = true
}

resource "postgresql_role" "role_all_with_grant" {
  name = "role_all_with_grant"
}

resource "postgresql_schema" "test1" {
  name = "foo"
}

resource "postgresql_schema" "test2" {
  name = "bar"
  owner = "${postgresql_role.role_all_without_grant.name}"
  if_not_exists = false

  policy {
    create = true
    usage = true
    role = "${postgresql_role.role_all_without_grant.name}"
  }
}

resource "postgresql_schema" "test3" {
  name = "baz"
  owner = "${postgresql_role.role_all_without_grant.name}"
  if_not_exists = true

  policy {
    create_with_grant = true
    usage_with_grant = true
    role = "${postgresql_role.role_all_with_grant.name}"
  }

  policy {
    create = true
    usage = true
    role = "${postgresql_role.role_all_without_grant.name}"
  }
}
`

const testAccPostgresqlSchemaGrant1 = `
resource "postgresql_role" "all_without_grant_stay" {
  name = "all_without_grant_stay"
}

resource "postgresql_role" "all_without_grant_drop" {
  name = "all_without_grant_drop"
}

resource "postgresql_role" "policy_compose" {
  name = "policy_compose"
}

resource "postgresql_role" "policy_move" {
  name = "policy_move"
}

resource "postgresql_role" "all_with_grantstay" {
  name = "all_with_grantstay"
}

resource "postgresql_role" "all_with_grantdrop" {
  name = "all_with_grantdrop"
}

resource "postgresql_schema" "test4" {
  name = "test4"
  owner = "${postgresql_role.all_without_grant_stay.name}"

  policy {
    create = true
    usage = true
    role = "${postgresql_role.all_without_grant_stay.name}"
  }

  policy {
    create = true
    usage = true
    role = "${postgresql_role.all_without_grant_drop.name}"
  }

  policy {
    create = true
    usage = true
    role = "${postgresql_role.policy_compose.name}"
  }

  policy {
    create = true
    usage = true
    role = "${postgresql_role.policy_move.name}"
  }

  policy {
    create_with_grant = true
    usage_with_grant = true
    role = "${postgresql_role.all_with_grantstay.name}"
  }

  policy {
    create_with_grant = true
    usage_with_grant = true
    role = "${postgresql_role.all_with_grantdrop.name}"
  }

  policy {
    create_with_grant = true
    usage_with_grant = true
    role = "${postgresql_role.policy_compose.name}"
  }
}
`

const testAccPostgresqlSchemaGrant2 = `
resource "postgresql_role" "all_without_grant_stay" {
  name = "all_without_grant_stay"
}

resource "postgresql_role" "all_without_grant_drop" {
  name = "all_without_grant_drop"
}

resource "postgresql_role" "policy_compose" {
  name = "policy_compose"
}

resource "postgresql_role" "policy_move" {
  name = "policy_move"
}

resource "postgresql_role" "all_with_grantstay" {
  name = "all_with_grantstay"
}

resource "postgresql_role" "policy_new" {
  name = "policy_new"
}

resource "postgresql_schema" "test4" {
  name = "test4"
  owner = "${postgresql_role.all_without_grant_stay.name}"

  policy {
    create = true
    usage = true
    role = "${postgresql_role.all_without_grant_stay.name}"
  }

  policy {
    create = true
    usage = true
    role = "${postgresql_role.policy_compose.name}"
  }

  policy {
    create_with_grant = true
    usage_with_grant = true
    role = "${postgresql_role.all_with_grantstay.name}"
  }

  policy {
    create_with_grant = true
    usage_with_grant = true
    role = "${postgresql_role.policy_compose.name}"
  }

  policy {
    create_with_grant = true
    usage_with_grant = true
    role = "${postgresql_role.policy_move.name}"
  }

  policy {
    create = true
    usage = true
    role = "${postgresql_role.policy_new.name}"
  }
}
`
