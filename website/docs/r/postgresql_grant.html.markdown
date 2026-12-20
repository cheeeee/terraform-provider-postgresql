---
layout: "postgresql"
page_title: "PostgreSQL: postgresql_grant"
sidebar_current: "docs-postgresql-resource-postgresql_grant"
description: |-
  Creates and manages privileges given to a user for a database schema.
---

# postgresql\_grant

The ``postgresql_grant`` resource creates and manages privileges given to a user for a database schema.

See [PostgreSQL documentation](https://www.postgresql.org/docs/current/sql-grant.html)

~> **Note:** This resource needs Postgresql version 9 or above.
~> **Note:** Using column & table grants on the _same_ table with the _same_ privileges can lead to unexpected behaviours.
~> **Note:** The `parameter` object type needs PostgreSQL 15 or above.

## Usage

```hcl
# Grant SELECT privileges on 2 tables
resource "postgresql_grant" "readonly_tables" {
  database    = "test_db"
  role        = "test_role"
  schema      = "public"
  object_type = "table"
  objects     = ["table1", "table2"]
  privileges  = ["SELECT"]
}

# Grant SELECT & INSERT privileges on 2 columns in 1 table
resource "postgresql_grant" "read_insert_column" {
  database    = "test_db"
  role        = "test_role"
  schema      = "public"
  object_type = "column"
  objects     = ["table1"]
  columns     = ["col1", "col2"]
  privileges  = ["UPDATE", "INSERT"]
}
```

## Argument Reference

* `role` - (Required) The name of the role to grant privileges on, Set it to "public" for all roles.
* `database` - (Required) The database to grant privileges on for this role. When `object_type` is "database", the provider does not connect to it: the privileges of the databases are changed from the database of the provider, so the connected user does not need to be allowed to connect to it (e.g.: once CONNECT is revoked from PUBLIC on a database of another role). The resources which manage objects in that database (the grants on its schemas and tables, the default privileges, the extensions...) still connect to it: once CONNECT is revoked from PUBLIC, a connected user who is neither a superuser nor the owner of the database needs CONNECT on it to manage them.
* `schema` - The database schema to grant privileges on for this role (Required except if object_type is "database", "foreign_data_wrapper", "foreign_server", "language", "large_object", "parameter" or "tablespace")
* `object_type` - (Required) The PostgreSQL object type to grant the privileges on (one of: database, schema, table, sequence, function, procedure, routine, foreign_data_wrapper, foreign_server, column, domain, type, language, large_object, parameter, tablespace).
* `privileges` - (Required) The list of privileges to grant. There are different kinds of privileges: SELECT, INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER, MAINTAIN (PostgreSQL 17 or above), CREATE, CONNECT, TEMPORARY, EXECUTE, USAGE, SET, ALTER SYSTEM, and ALL. An empty list could be provided to revoke all privileges for this role. The privileges of an object type are the ones of the PostgreSQL documentation for this object type, `ALL` stands for all of them.
* `objects` - (Optional) The objects upon which to grant the privileges. An empty list (the default) means to grant permissions on *all* objects of the specified type. You cannot specify this option if the `object_type` is `database` or `schema`. When `object_type` is `column`, only one value is allowed. When `object_type` is `foreign_data_wrapper` or `foreign_server`, only one value is allowed.
  The object types `domain`, `type`, `language`, `large_object`, `parameter` and `tablespace` have no "all objects" form in PostgreSQL: their `objects` are mandatory and they are named as follows:
  * `domain` and `type`: the names of the domains or types, in the `schema`.
  * `language` and `tablespace`: the names of the languages or tablespaces.
  * `large_object`: the OIDs of the large objects, as strings (e.g.: `["16384"]`).
  * `parameter`: the names of the configuration parameters (e.g.: `["work_mem"]`).
  The objects of the types `function`, `procedure` and `routine` are given by their name, which applies to all the overloads of that name, or by their name and argument types, written as in the PostgreSQL statement and without the schema (e.g.: `["f(integer)", "g(varchar(10), numeric(10,2))"]`). The argument list may contain argument names and modes (`IN a text`), array types (`integer[]`), schema-qualified types and, between double quotes, types whose name needs quoting. Type modifiers (`varchar(10)`) are accepted but ignored by PostgreSQL to identify a function: `f(varchar(10))` and `f(varchar)` are the same function. The signature is compared with the functions of the database, not as a string, so that two overloads of the same name are told apart. A change made outside of Terraform on one overload is detected for the resource which lists this overload only. When several objects are listed in one resource, the privileges of the first object which differs from the state are the ones recorded in the state: use one resource per function if their privileges are not the same.
* `columns` - (Optional) The columns upon which to grant the privileges. Required when `object_type` is `column`. You cannot specify this option if the `object_type` is not `column`.
* `with_grant_option` - (Optional) Whether the recipient of these privileges can grant the same privileges to others. Defaults to false. It cannot be set when `role` is "public": PostgreSQL does not allow to grant options to PUBLIC.
* `granted_by` - (Optional) The role recorded as the grantor of the privileges: the statements are `GRANT ... GRANTED BY` and `REVOKE ... GRANTED BY`. It requires PostgreSQL 19 or above (the older versions only accept the current user, and the provider refuses the argument with an error), and the grantor must be the owner of the object or a role which has the grant option on these privileges; the connected user must be a superuser or a member of the grantor, or the provider joins the owner of the object as it does without `granted_by`. Only the privileges granted by this role are read, changed and removed by the resource: the ones which another role granted to the same `role` are left alone, and are not seen as a change. Changing it forces a new resource. When it is not set, the statements and the read-back are the same as without the argument, on every version. The resource has no import: `postgresql_grant` cannot be imported.

PostgreSQL lets only the owner of an object, or a role which has the grant option on it, change its privileges: anyone else only gets a warning that no privileges were granted or revoked, and no error. When the connected user is not a superuser (e.g.: on AWS RDS, Cloud SQL or Azure), the provider makes it a member of the owners of the objects during the change, and only during it: the owner of the `database`, the owners of the `foreign_data_wrapper`, `foreign_server`, `language`, `tablespace`, `type`, `domain` and `large_object` objects, and the owners of the schema and of its tables for the other object types. An object of `pg_database_owner` is changed as the owner of the database. From PostgreSQL 16, the connected user needs the ADMIN option on these owners, which it has on the roles it created. A superuser cannot be granted to a user who is not one: the objects of a superuser can only be granted by a superuser, or by a role which has the grant option on them. This is always the case of `parameter`, whose privileges are granted by the superuser, and of `foreign_data_wrapper`, which only a superuser can own, and usually the case of `language` and `tablespace`.


## Examples

Grant USAGE on a type, and SET on a configuration parameter:

```hcl
resource "postgresql_grant" "type_usage" {
  database    = "test_db"
  role        = "test_role"
  schema      = "public"
  object_type = "type"
  objects     = ["my_enum"]
  privileges  = ["USAGE"]
}

resource "postgresql_grant" "work_mem_set" {
  database    = "test_db"
  role        = "test_role"
  object_type = "parameter"
  objects     = ["work_mem"]
  privileges  = ["SET"]
}
```

Revoke default accesses for public schema:

```hcl
resource "postgresql_grant" "revoke_public" {
  database    = "test_db"
  role        = "public"
  schema      = "public"
  object_type = "schema"
  privileges  = []
}
```
