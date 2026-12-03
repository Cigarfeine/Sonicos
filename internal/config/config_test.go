package config

import (
	"strings"
	"testing"
)

func TestNormalizePostgresURLSupabasePooler(t *testing.T) {
	txPooler, err := normalizePostgresURL("postgresql://postgres.ref:pass@aws-0-us-east-1.pooler.supabase.com:6543/postgres")
	if err != nil {
		t.Fatalf("normalize tx pooler: %v", err)
	}
	if !strings.Contains(txPooler, "default_query_exec_mode=simple_protocol") {
		t.Fatalf("expected simple_protocol on port 6543, got %s", txPooler)
	}
	if !strings.Contains(txPooler, "sslmode=require") {
		t.Fatalf("expected sslmode=require, got %s", txPooler)
	}

	sessPooler, err := normalizePostgresURL("postgresql://postgres.ref:pass@aws-0-us-east-1.pooler.supabase.com:5432/postgres")
	if err != nil {
		t.Fatalf("normalize session pooler: %v", err)
	}
	if strings.Contains(sessPooler, "default_query_exec_mode=simple_protocol") {
		t.Fatalf("did not expect simple_protocol on port 5432 session pooler, got %s", sessPooler)
	}
}
