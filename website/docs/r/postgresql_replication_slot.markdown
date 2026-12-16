---
layout: "postgresql"
page_title: "PostgreSQL: postgresql_replication_slot"
sidebar_current: "docs-postgresql-resource-postgresql_replication_slot"
description: |-
Creates and manages a replication slot on a PostgreSQL server.
---

# postgresql\_replication\_slot

The ``postgresql_replication_slot`` resource creates and manages a replication slot on a PostgreSQL
server.

## Deletion

With `create_slot = false`, dropping a subscription leaves the slot on the publisher.
The publisher can still be releasing the slot when Terraform starts deleting it. Reference
the slot in the subscription (`slot_name = postgresql_replication_slot.my_slot.name`) so
Terraform destroys the subscription first.

The provider checks `pg_replication_slots` until the slot is inactive, then calls
`pg_drop_replication_slot` once. It does not disconnect consumers or retry a failed drop.
If a consumer reconnects between the check and the drop, PostgreSQL can still return
`55006` (object in use). Stop the consumer before running Terraform again.

The default delete timeout is one minute. To change it, add a `timeouts` block to the slot:

```hcl
timeouts {
  delete = "2m"
}
```

Only the catalog checks repeat. Unlike the replication protocol's `DROP_REPLICATION_SLOT ... WAIT`,
these checks cannot leave a pending drop on the publisher if the provider disconnects while waiting.
They use the ordinary SQL connection and require no permission to signal other sessions.

## Usage

```hcl
resource "postgresql_replication_slot" "my_slot" {
  name  = "my_slot"
  plugin = "test_decoding"
}
```

## Argument Reference

* `name` - (Required) The name of the replication slot.
* `plugin` - (Required) Sets the output plugin.
* `database` - (Optional) Which database to create the replication slot on. Defaults to provider database.
* `two_phase` - (Optional) Enables two-phase decoding of the replication slot. Requires PostgreSQL 14 or newer. Changing it replaces the slot.
* `failover` - (Optional) Enables the replication slot to be synchronized to standbys, for failover. Requires PostgreSQL 17 or newer. Changing it replaces the slot.

~> **Note:** `two_phase` and `failover` can only be set when the slot is created: a change replaces the slot, which drops it.

~> **Note:** A subscription changes the slot it uses: `postgresql_subscription` with `two_phase = true` and
`create_slot = false` enables two-phase decoding on its slot once its tables are synchronized, and a change of
`failover` on an existing subscription changes it on its slot too (a subscription created with `failover = true` on
an existing slot leaves the slot as it is). The next plan then reports the new value of the slot as a change made
outside of Terraform and proposes to replace the slot, which would break the replication. Give the slot the same
values as the subscription, or let the subscription decide:

```hcl
resource "postgresql_replication_slot" "sub" {
  name   = "sub"
  plugin = "pgoutput"

  lifecycle {
    ignore_changes = [two_phase, failover]
  }
}
```
