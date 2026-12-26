package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMigrationsAndCRUD(t *testing.T) {
	ctx := context.Background()
	dsn := filepath.Join(t.TempDir(), "test.db")
	d, err := Open(ctx, "sqlite", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = d.Close() }()

	// Idempotent re-migrate
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("re-migrate: %v", err)
	}

	rules, err := d.ListAlertRules(ctx)
	if err != nil || len(rules) < 6 {
		t.Fatalf("expected seeded alert rules >= 6, got %d err=%v", len(rules), err)
	}

	// Postgres rebind check
	pg := &DB{Driver: "postgres"}
	got := pg.Rebind("SELECT * FROM users WHERE a = ? AND b = '?' AND c = ?")
	want := "SELECT * FROM users WHERE a = $1 AND b = '?' AND c = $2"
	if got != want {
		t.Fatalf("rebind mismatch: got %q want %q", got, want)
	}

	// Subscription CRUD
	sub := &Subscription{
		Name:            "GreenCloud Tokyo",
		Category:        "vps",
		Vendor:          "greencloudvps",
		BillingType:     "fixed",
		Currency:        "USD",
		Amount:          25,
		BillingCycle:    "annual",
		NextRenewalDate: "2027-01-15",
		AutoRenew:       true,
		Status:          "active",
		LinkedEntity:    "jp-tyo-01",
		TrafficQuotaGB:  1000,
		TrafficResetDay: 15,
		Tags:            []string{"homelab", "jp"},
	}
	if err := d.CreateSubscription(ctx, sub); err != nil {
		t.Fatalf("create sub: %v", err)
	}
	loaded, err := d.GetSubscription(ctx, sub.ID)
	if err != nil || loaded == nil || loaded.Name != sub.Name || len(loaded.Tags) != 2 {
		t.Fatalf("get sub failed: %#v err=%v", loaded, err)
	}
	if err := d.CreateBill(ctx, &Bill{
		SubscriptionID: sub.ID,
		Title:          sub.Name,
		Vendor:         sub.Vendor,
		Category:       sub.Category,
		PaidDate:       "2026-01-15",
		PeriodStart:    "2026-01-15",
		PeriodEnd:      "2027-01-15",
		ListAmount:     25,
		PaidAmount:     25,
		Currency:       "USD",
		BaseAmount:     180,
		BaseCurrency:   "CNY",
		FXRate:         7.2,
		FXSource:       "auto",
		Notes:          "renewed",
	}); err != nil {
		t.Fatalf("create bill: %v", err)
	}
	bills, err := d.ListBills(ctx, sub.ID)
	if err != nil || len(bills) != 1 {
		t.Fatalf("expected 1 bill, got %d err=%v", len(bills), err)
	}
}
