# Configuration used by run.sh to test grants whose objects are dropped
# outside of Terraform. The role, the schema, its tables and its function are
# created and dropped by run.sh.

terraform {
  required_providers {
    postgresql = {
      source = "cheeeee/postgresql"
    }
  }
}

variable "pg_host" {
  type = string
}

variable "pg_port" {
  type    = number
  default = 5432
}

variable "pg_user" {
  type = string
}

variable "pg_password" {
  type      = string
  sensitive = true
}

variable "pg_sslmode" {
  type    = string
  default = "require"
}

variable "tables" {
  type    = list(string)
  default = ["t1", "t2", "t3"]
}

variable "table_privileges" {
  type    = list(string)
  default = ["SELECT", "INSERT"]
}

provider "postgresql" {
  host      = var.pg_host
  port      = var.pg_port
  username  = var.pg_user
  password  = var.pg_password
  sslmode   = var.pg_sslmode
  superuser = false
}

resource "postgresql_grant" "tables" {
  database    = "postgres"
  role        = "e2e_dropped_reader"
  schema      = "e2e_dropped"
  object_type = "table"
  objects     = var.tables
  privileges  = var.table_privileges
}

resource "postgresql_grant" "function" {
  database    = "postgres"
  role        = "e2e_dropped_reader"
  schema      = "e2e_dropped"
  object_type = "function"
  objects     = ["f(integer)"]
  privileges  = ["EXECUTE"]
}
