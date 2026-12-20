package postgresql

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

func resourcePostgreSQLReplicationSlot() *schema.Resource {
	return &schema.Resource{
		Create:        PGResourceFunc(resourcePostgreSQLReplicationSlotCreate),
		Read:          PGResourceFunc(resourcePostgreSQLReplicationSlotRead),
		DeleteContext: resourcePostgreSQLReplicationSlotDelete,
		Exists:        PGResourceExistsFunc(resourcePostgreSQLReplicationSlotExists),
		Timeouts: &schema.ResourceTimeout{
			Delete: schema.DefaultTimeout(time.Minute),
		},
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: map[string]*schema.Schema{
			"name": {
				Type:     schema.TypeString,
				Required: true,
				ForceNew: true,
			},
			"database": {
				Type:        schema.TypeString,
				Optional:    true,
				Computed:    true,
				ForceNew:    true,
				Description: "Sets the database to add the replication slot to",
			},
			"plugin": {
				Type:        schema.TypeString,
				Required:    true,
				ForceNew:    true,
				Description: "Sets the output plugin to use",
			},
			"two_phase": {
				Type:        schema.TypeBool,
				Optional:    true,
				ForceNew:    true,
				Description: "Enables two-phase decoding of the replication slot (PostgreSQL 14 or newer)",
			},
			"failover": {
				Type:        schema.TypeBool,
				Optional:    true,
				ForceNew:    true,
				Description: "Enables the replication slot to be synchronized to standbys for failover (PostgreSQL 17 or newer)",
			},
		},
	}
}

func resourcePostgreSQLReplicationSlotCreate(db *DBConnection, d *schema.ResourceData) error {

	name := d.Get("name").(string)
	plugin := d.Get("plugin").(string)
	twoPhase := d.Get("two_phase").(bool)
	failover := d.Get("failover").(bool)
	databaseName := getDatabaseForReplicationSlot(d, db.client.databaseName)

	if twoPhase && !db.featureSupported(featureLogicalSlotTwoPhase) {
		return fmt.Errorf("attribute two_phase requires PostgreSQL 14 or newer, the server runs PostgreSQL %s", db.version)
	}
	if failover && !db.featureSupported(featureLogicalSlotFailover) {
		return fmt.Errorf("attribute failover requires PostgreSQL 17 or newer, the server runs PostgreSQL %s", db.version)
	}

	// NB: we use initConnection instead of startTransaction so that replication slots can be managed on replica servers too, for cascading replication
	dbc, err := initConnection(db.client, databaseName)
	if err != nil {
		return err
	}

	sql := "SELECT FROM pg_create_logical_replication_slot($1, $2"
	args := []interface{}{name, plugin}
	if twoPhase {
		args = append(args, true)
		sql += fmt.Sprintf(", twophase => $%d", len(args))
	}
	if failover {
		args = append(args, true)
		sql += fmt.Sprintf(", failover => $%d", len(args))
	}
	sql += ")"
	if _, err := dbc.Exec(sql, args...); err != nil {
		return err
	}

	d.SetId(generateReplicationSlotID(d, databaseName))

	return resourcePostgreSQLReplicationSlotReadImpl(db, d)
}

func resourcePostgreSQLReplicationSlotExists(db *DBConnection, d *schema.ResourceData) (bool, error) {

	var ReplicationSlotName string

	database, replicationSlotName, err := getDBReplicationSlotName(d, db.client)
	if err != nil {
		return false, err
	}

	// Check if the database exists
	exists, err := dbExists(db, database)
	if err != nil || !exists {
		return false, err
	}

	// NB: we use initConnection instead of startTransaction so that replication slots can be managed on replica servers too, for cascading replication
	dbc, err := initConnection(db.client, database)
	if err != nil {
		return false, err
	}

	query := "SELECT slot_name FROM pg_catalog.pg_replication_slots WHERE slot_name = $1 and database = $2"
	err = dbc.QueryRow(query, replicationSlotName, database).Scan(&ReplicationSlotName)
	switch {
	case err == sql.ErrNoRows:
		return false, nil
	case err != nil:
		return false, err
	}

	return true, nil
}

func resourcePostgreSQLReplicationSlotRead(db *DBConnection, d *schema.ResourceData) error {
	return resourcePostgreSQLReplicationSlotReadImpl(db, d)
}

func resourcePostgreSQLReplicationSlotReadImpl(db *DBConnection, d *schema.ResourceData) error {
	database, replicationSlotName, err := getDBReplicationSlotName(d, db.client)
	if err != nil {
		return err
	}

	// NB: we use initConnection instead of startTransaction so that replication slots can be managed on replica servers too, for cascading replication
	dbc, err := initConnection(db.client, database)
	if err != nil {
		return err
	}

	var replicationSlotPlugin string
	var twoPhase, failover bool
	columns := "plugin"
	dest := []interface{}{&replicationSlotPlugin}
	if db.featureSupported(featureLogicalSlotTwoPhase) {
		columns += ", two_phase"
		dest = append(dest, &twoPhase)
	}
	if db.featureSupported(featureLogicalSlotFailover) {
		columns += ", failover"
		dest = append(dest, &failover)
	}
	query := fmt.Sprintf(`SELECT %s `+
		`FROM pg_catalog.pg_replication_slots `+
		`WHERE slot_name = $1 AND database = $2`, columns)
	err = dbc.QueryRow(query, replicationSlotName, database).Scan(dest...)
	switch {
	case err == sql.ErrNoRows:
		log.Printf("[WARN] PostgreSQL ReplicationSlot (%s) not found for database %s", replicationSlotName, database)
		d.SetId("")
		return nil
	case err != nil:
		return fmt.Errorf("error reading ReplicationSlot: %w", err)
	}

	d.Set("name", replicationSlotName)
	d.Set("plugin", replicationSlotPlugin)
	d.Set("database", database)
	if db.featureSupported(featureLogicalSlotTwoPhase) {
		d.Set("two_phase", twoPhase)
	}
	if db.featureSupported(featureLogicalSlotFailover) {
		d.Set("failover", failover)
	}
	d.SetId(generateReplicationSlotID(d, database))

	return nil
}

func resourcePostgreSQLReplicationSlotDelete(ctx context.Context, data *schema.ResourceData, meta any) diag.Diagnostics {
	client := meta.(*Client)
	database, name, err := getDBReplicationSlotName(data, client)
	if err != nil {
		return diag.FromErr(err)
	}
	db, err := initConnection(client, database)
	if err != nil {
		return diag.FromErr(err)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return diag.FromErr(err)
	}
	defer func() { _ = conn.Close() }()

	const slot = ` FROM pg_catalog.pg_replication_slots
		WHERE slot_name = $1 AND database = current_database() AND slot_type = 'logical'`
	err = waitForInactiveSlot(ctx, func() (bool, error) {
		var active bool
		err := conn.QueryRowContext(ctx, "SELECT active"+slot, name).Scan(&active)
		return active, err
	})
	switch err {
	case sql.ErrNoRows:
	case nil:
		if _, err := conn.ExecContext(ctx, "SELECT pg_catalog.pg_drop_replication_slot(slot_name)"+slot, name); err != nil {
			return diag.FromErr(err)
		}
	default:
		return diag.Errorf("waiting for replication slot %q in %q to become inactive: %s", name, database, err)
	}

	data.SetId("")
	return nil
}

func waitForInactiveSlot(ctx context.Context, active func() (bool, error)) error {
	for {
		busy, err := active()
		if err != nil || !busy {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func getDatabaseForReplicationSlot(d *schema.ResourceData, databaseName string) string {
	if v, ok := d.GetOk("database"); ok {
		databaseName = v.(string)
	}

	return databaseName
}

func generateReplicationSlotID(d *schema.ResourceData, databaseName string) string {
	return strings.Join([]string{
		databaseName,
		d.Get("name").(string),
	}, ".")
}

// getDBReplicationSlotName returns database and replication slot name. If we are importing this
// resource, they will be parsed from the resource ID (it will return an error if parsing failed)
// otherwise they will be simply get from the state.
func getDBReplicationSlotName(d *schema.ResourceData, client *Client) (string, string, error) {
	database := getDatabaseForReplicationSlot(d, client.databaseName)
	replicationSlotName := d.Get("name").(string)

	// When importing, we have to parse the ID to find replication slot and database names.
	if replicationSlotName == "" {
		parsed := strings.Split(d.Id(), ".")
		if len(parsed) != 2 {
			return "", "", fmt.Errorf("replication Slot ID %s has not the expected format 'database.replication_slot': %v", d.Id(), parsed)
		}
		database = parsed[0]
		replicationSlotName = parsed[1]
	}
	return database, replicationSlotName, nil
}
