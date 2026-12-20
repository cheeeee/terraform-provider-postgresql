package postgresql

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

func TestWaitForInactiveSlot(t *testing.T) {
	denied := errors.New("permission denied")
	for _, test := range []struct {
		name       string
		busyChecks int
		readErr    error
	}{
		{"inactive", 0, nil},
		{"released", 2, nil},
		{"gone", 1, sql.ErrNoRows},
		{"denied", 0, denied},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checks := 0
				err := waitForInactiveSlot(t.Context(), func() (bool, error) {
					checks++
					if checks <= test.busyChecks {
						return true, nil
					}
					return false, test.readErr
				})
				if err != test.readErr || checks != test.busyChecks+1 {
					t.Fatalf("got %v after %d checks, want %v after %d", err, checks, test.readErr, test.busyChecks+1)
				}
			})
		})
	}

	t.Run("cancel during wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			start := time.Now()
			err := waitForInactiveSlot(ctx, func() (bool, error) {
				cancel()
				return true, nil
			})
			if err != context.Canceled || time.Since(start) != 0 {
				t.Fatalf("expected immediate cancellation, got %v after %s", err, time.Since(start))
			}
		})
	})
}

func TestAccPostgresqlReplicationSlot_ActiveDelete(t *testing.T) {
	skipIfNotAcc(t)
	testAccPreCheck(t)
	testCheckCanCreateLogicalReplicationSlot(t)
	client := testAccProvider.Meta().(*Client)
	db, err := client.Connect()
	if err != nil {
		t.Fatal(err)
	}
	holder, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Close() }()
	const name = "tf_busy_slot"
	if _, err := holder.ExecContext(t.Context(), "SELECT pg_create_logical_replication_slot($1, 'test_decoding', true)", name); err != nil {
		t.Fatal(err)
	}

	slot := resourcePostgreSQLReplicationSlot()
	data := schema.TestResourceDataRaw(t, slot.Schema, map[string]any{"name": name, "plugin": "test_decoding"})
	id := generateReplicationSlotID(data, client.databaseName)
	data.SetId(id)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	diagnostics := slot.DeleteContext(ctx, data, client)
	if !diagnostics.HasError() || !strings.Contains(diagnostics[0].Summary, name) || ctx.Err() != context.DeadlineExceeded {
		t.Fatalf("expected a timeout waiting for %s, got %v", name, diagnostics)
	}
	if data.Id() != id {
		t.Fatalf("slot ID after timeout = %q, want %q", data.Id(), id)
	}
	var active bool
	err = holder.QueryRowContext(t.Context(), `SELECT active_pid = pg_backend_pid()
		FROM pg_replication_slots WHERE slot_name = $1`, name).Scan(&active)
	if err != nil || !active {
		t.Fatalf("slot holder no longer active: %v", err)
	}
}
