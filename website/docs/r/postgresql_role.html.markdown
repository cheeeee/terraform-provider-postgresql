---
layout: "postgresql"
page_title: "PostgreSQL: postgresql_role"
sidebar_current: "docs-postgresql-resource-postgresql_role"
description: |-
  Creates and manages a role on a PostgreSQL server.
---

# postgresql\_role

The ``postgresql_role`` resource creates and manages a role on a PostgreSQL
server.

When a ``postgresql_role`` resource is removed, the PostgreSQL ROLE will
automatically run a [`REASSIGN
OWNED`](https://www.postgresql.org/docs/current/static/sql-reassign-owned.html)
and [`DROP
OWNED`](https://www.postgresql.org/docs/current/static/sql-drop-owned.html) to
the `CURRENT_USER` (normally the connected user for the provider).  If the
specified PostgreSQL ROLE owns objects in multiple PostgreSQL databases in the
same PostgreSQL Cluster, one PostgreSQL provider per database must be created
and all but the final ``postgresql_role`` must specify a `skip_drop_role`.

~> **Note:** All arguments including role name and password will be stored in the raw state as plain-text.
[Read more about sensitive data in state](https://www.terraform.io/docs/state/sensitive-data.html).

~> **Note:** For enhanced security, consider using the `password_wo` and `password_wo_version` attributes
instead of `password`. The write-only password attributes prevent the password from being stored in
the Terraform state file while still allowing password management through version-controlled updates.

## Usage

```hcl
resource "postgresql_role" "my_role" {
  name     = "my_role"
  login    = true
  password = "mypass"
}

resource "postgresql_role" "my_replication_role" {
  name             = "replication_role"
  replication      = true
  login            = true
  connection_limit = 5
  password         = "md5c98cbfeb6a347a47eb8e96cfb4c4b890"
}

# Example using write-only password (password not stored in state)
resource "postgresql_role" "secure_role" {
  name                = "secure_role"
  login               = true
  password_wo         = "secure_password_123"
  password_wo_version = "1"
}
```

## Write-Only Password Management

The `password_wo` and `password_wo_version` attributes provide a secure way to manage role passwords
without storing them in the Terraform state file:

* **Security**: The password value is never stored in the state file, reducing the risk of exposure
* **Version Control**: Password updates are controlled through the `password_wo_version` attribute
* **Idempotency**: Terraform only updates the password when the version changes, not on every apply

To change a password when using write-only attributes:

1. Update the `password_wo` value with the new password
2. Increment or change the `password_wo_version` value
3. Apply the configuration

**Example of password rotation:**

```hcl
# Initial password setup
resource "postgresql_role" "app_user" {
  name                = "app_user"
  login               = true
  password_wo         = "initial_password_123"
  password_wo_version = "1"
}

# To rotate the password, update both attributes:
# password_wo         = "new_password_456"
# password_wo_version = "2"
```

## Argument Reference

* `name` - (Required) The name of the role. Must be unique on the PostgreSQL
  server instance where it is configured.

* `superuser` - (Optional) Defines whether the role is a "superuser", and
  therefore can override all access restrictions within the database.  Default
  value is `false`.

* `create_database` - (Optional) Defines a role's ability to execute `CREATE
  DATABASE`.  Default value is `false`.

* `create_role` - (Optional) Defines a role's ability to execute `CREATE ROLE`.
  A role with this privilege can also alter and drop other roles.  Default value
  is `false`.

* `inherit` - (Optional) Defines whether a role "inherits" the privileges of
  roles it is a member of.  Default value is `true`.

* `login` - (Optional) Defines whether role is allowed to log in.  Roles without
  this attribute are useful for managing database privileges, but are not users
  in the usual sense of the word.  Default value is `false`.

* `replication` - (Optional) Defines whether a role is allowed to initiate
  streaming replication or put the system in and out of backup mode.  Default
  value is `false`

* `bypass_row_level_security` - (Optional) Defines whether a role bypasses every
  row-level security (RLS) policy.  Default value is `false`.

* `connection_limit` - (Optional) If this role can log in, this specifies how
  many concurrent connections the role can establish. `-1` (the default) means no
  limit.

* `encrypted_password` - (Optional) Defines whether the password is stored
  encrypted in the system catalogs.  Default value is `true`.  NOTE: this value
  is always set (to the conservative and safe value), but may interfere with the
  behavior of
  [PostgreSQL's `password_encryption` setting](https://www.postgresql.org/docs/current/static/runtime-config-connection.html#GUC-PASSWORD-ENCRYPTION).
  `false` is refused at plan time for PostgreSQL 10 and above, where the server
  no longer supports `UNENCRYPTED PASSWORD`.

* `password` - (Optional) Sets the role's password. A password is only of use
  for roles having the `login` attribute set to true. The magic value `NULL`
  removes the password (`ALTER ROLE ... PASSWORD NULL`): the role cannot log in
  with a password anymore. Removing the `password` attribute from the
  configuration does **not** remove the password of the role, it keeps the one
  which is set: use `password = "NULL"` to remove it.

* `password_wo` - (Optional) Sets the role's password without storing it in the state file.
  This is useful for managing passwords securely. Must be used together with `password_wo_version`.
  Conflicts with `password`.

* `password_wo_version` - (Optional) Prevents applies from updating the role password on every
  apply unless the value changes. This version string should be updated whenever you want to
  change the password specified in `password_wo`. Must be used together with `password_wo`.
  Conflicts with `password`.

* `roles` - (Optional) Defines list of roles which will be granted to this new role
  (`GRANT role TO this_role`, the same as `CREATE ROLE ... IN ROLE`). The memberships
  have the default options of PostgreSQL: use the
  [`postgresql_grant_role`](postgresql_grant_role.html) resource (with `ignore_changes = [roles]`
  here) for a membership with `with_admin_option`, `with_inherit_option` or `with_set_option`.
  On update, only the roles which are added to or removed from the list are granted or revoked.
  The `ROLE` and `ADMIN` clauses of `CREATE ROLE` (the roles which are members of the new role)
  are expressed with `postgresql_grant_role`, with `role` set to the member.

* `search_path` - (Optional) Alters the search path of this new role. Note that
  due to limitations in the implementation, values cannot contain the substring
  `", "`.

* `valid_until` - (Optional) Defines the date and time after which the role's
  password is no longer valid.  Established connections past this `valid_time`
  will have to be manually terminated.  This value corresponds to a PostgreSQL
  datetime. If omitted, empty, or the magic value `NULL` is used, `valid_until` will be
  set to `infinity` (removing the attribute removes the expiry).  Default is `NULL`, therefore `infinity`.

* `skip_drop_role` - (Optional) When a PostgreSQL ROLE exists in multiple
  databases and the ROLE is dropped, the
  [cleanup of ownership of objects](https://www.postgresql.org/docs/current/static/role-removal.html)
  in each of the respective databases must occur before the ROLE can be dropped
  from the catalog.  Set this option to true when there are multiple databases
  in a PostgreSQL cluster using the same PostgreSQL ROLE for object ownership.
  This is the third and final step taken when removing a ROLE from a database.

* `skip_reassign_owned` - (Optional) When a PostgreSQL ROLE exists in multiple
  databases and the ROLE is dropped, a
  [`REASSIGN OWNED`](https://www.postgresql.org/docs/current/static/sql-reassign-owned.html) in
  must be executed on each of the respective databases before the `DROP ROLE`
  can be executed to drop the ROLE from the catalog.  This is the first and
  second steps taken when removing a ROLE from a database (the second step being
  an implicit
  [`DROP OWNED`](https://www.postgresql.org/docs/current/static/sql-drop-owned.html)).

* `statement_timeout` - (Optional) Defines [`statement_timeout`](https://www.postgresql.org/docs/current/runtime-config-client.html#RUNTIME-CONFIG-CLIENT-STATEMENT) setting for this role which allows to abort any statement that takes more than the specified amount of time, in milliseconds.
  `0`, like no value, means that the role has no setting of its own (`ALTER ROLE ... RESET`):
  the one of the database or of the server applies. See [Statement and idle timeouts](#statement-and-idle-timeouts) below.

* `idle_in_transaction_session_timeout` - (Optional) Defines [`idle_in_transaction_session_timeout`](https://www.postgresql.org/docs/current/runtime-config-client.html#GUC-IDLE-IN-TRANSACTION-SESSION-TIMEOUT)
  setting for this role which terminates any session with an open transaction that has been idle for longer
  than the specified amount of time, in milliseconds. `0`, like no value, means that the role has no setting
  of its own. See [Statement and idle timeouts](#statement-and-idle-timeouts) below.

* `assume_role` - (Optional) Defines the role to switch to at login via [`SET ROLE`](https://www.postgresql.org/docs/current/sql-set-role.html).

* `parameters` - (Optional) A map of
  [configuration parameters](https://www.postgresql.org/docs/current/runtime-config.html)
  set for this role with
  [`ALTER ROLE ... SET`](https://www.postgresql.org/docs/current/sql-alterrole.html),
  they are the session defaults of the role. See [Parameters](#parameters) below.

* `database_parameters` - (Optional) Blocks of configuration parameters set for this
  role in a database with
  [`ALTER ROLE ... IN DATABASE ... SET`](https://www.postgresql.org/docs/current/sql-alterrole.html),
  see [Database parameters](#database-parameters) below.

## Parameters

```hcl
resource "postgresql_role" "app" {
  name  = "app"
  login = true

  parameters = {
    work_mem      = "64MB"
    timezone      = "UTC"
    "pgaudit.log" = "ddl, write"
  }
}
```

* The names must be lowercase (e.g.: `timezone`, not `TimeZone`).

* `search_path`, `statement_timeout`, `idle_in_transaction_session_timeout` and
  `role` cannot be set with `parameters`, use the dedicated attributes instead
  (`role` is managed by `assume_role`).

* Only the parameters which can be changed in a session can be set, PostgreSQL
  rejects the ones which need a reload or a restart of the server (e.g.:
  `shared_buffers`, `autovacuum`, `log_connections`), these ones are defined at
  the instance level (e.g.: with the DB parameter group on AWS RDS).

* The parameters which accept a list of identifiers (e.g.: `temp_tablespaces`, `session_preload_libraries`)
  are set as a comma-separated list, e.g.: `"auto_explain, pg_stat_statements"`.
  The elements can be double-quoted.

* When `parameters` is defined, it is the exhaustive list of the parameters of
  the role: the ones which are added, changed or removed outside of Terraform
  are reported in the plan and reverted on apply. Use `parameters = {}` to
  remove all of them.

* When `parameters` is not defined, the existing parameters of the role are
  read (they are available in the state and imported by `terraform import`)
  but never modified. Removing `parameters` from the resource therefore keeps
  the parameters which are currently set.

* The connected user needs to be allowed to set the parameter, some of them
  can be set only by a superuser (or by a member of `rds_superuser` on AWS RDS).

~> **Note:** `parameters` only stores the settings for the role. For the parameters
defined by an extension like [pgaudit](https://github.com/pgaudit/pgaudit),
the extension needs to be loaded on the server (`shared_preload_libraries`)
for the setting to have an effect, e.g.: with the DB parameter group on AWS RDS.

## Database parameters

```hcl
resource "postgresql_role" "app" {
  name  = "app"
  login = true

  parameters = {
    work_mem = "16MB"
  }

  database_parameters {
    database = "orders"
    parameters = {
      work_mem           = "64MB"
      extra_float_digits = "2"
    }
  }
}
```

* `database` - (Required) The name of the database, once per block.

* `parameters` - (Required) A map of parameters, with the same rules as the
  [`parameters`](#parameters) attribute of the role (lowercase names, `search_path`,
  `statement_timeout`, `idle_in_transaction_session_timeout` and `role` are reserved,
  lists of identifiers are comma-separated).

The settings of a role in a database win over the settings of the role, which win
over the settings of the database (`postgresql_database` `parameters`), so a session
of the role in this database uses `64MB` in the example above and `16MB` in the other databases.

* A block defines the exhaustive list of the parameters of the role in its database:
  the ones which are added, changed or removed outside of Terraform are reported in the plan
  and reverted on apply, `parameters = {}` removes all of them. Removing a block
  resets the parameters of the role in this database.

* The databases which have no block are never read or modified. When there is
  no `database_parameters` block at all, the existing settings are left untouched.

* `terraform import` reads the parameters of all the databases in which the role has some.

## Statement and idle timeouts

* A value which is set outside of Terraform, with a unit or not (e.g.:
  `ALTER ROLE app SET statement_timeout = '2min'`), is read in milliseconds the way
  PostgreSQL reads it: `2min` is `120000`, `1.5s` is `1500`, `500us` is `0`. The same value
  written another way is not a change: PostgreSQL keeps it as it is written.

* This provider does not set PostgreSQL's `0` (no timeout) for a role: in the provider, `0`
  means that the role has no setting of its own, like no value, as it always has. The SDK the
  provider is built with has no null for a number, so telling `0` from no value would need
  another value for "no setting", which would change existing roles on an upgrade of the
  provider. A setting of `0` made outside of Terraform is read as `0`, it is not a change either.
  To have practically no timeout for a role when the database or the server has one, set the
  largest value, `2147483647` (about 24.8 days).

## Import Example

`postgresql_role` supports importing resources.  Supposing the following
Terraform:

```hcl
provider "postgresql" {
  alias = "admindb"
}

resource "postgresql_role" "replication_role" {
  provider = "postgresql.admindb"

  name = "replication_name"
}
```

It is possible to import a `postgresql_role` resource with the following
command:

```
$ terraform import postgresql_role.replication_role replication_name
```

Where `replication_name` is the name of the role to import and
`postgresql_role.replication_role` is the name of the resource whose state will
be populated as a result of the command.
