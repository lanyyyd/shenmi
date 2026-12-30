package main

import (
	"path/filepath"
	"testing"
)

func TestConfigAIIdentityBackfillDoesNotAdoptHumanOrDuplicate(t *testing.T) {
	root := t.TempDir()
	cfg := &Config{DataDir: root, DBPath: filepath.Join(root, "app.db"), AdminUser: "admin", AdminPass: "test-only"}
	if err := initDB(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	human := execSQL("INSERT INTO users(username,password_hash,nickname,created_at) VALUES('ai','','小火人',1)")
	for _, prefs := range []map[string]any{
		{"enabled": false, "api_key": "local", "base_url": "http://127.0.0.1", "model": "mock"},
		{"enabled": true, "api_key": "", "base_url": "http://127.0.0.1", "model": "mock"},
	} {
		if err := ensureConfiguredAIUser(prefs); err != nil || aiUserID() != 0 {
			t.Fatalf("disabled/unconfigured: %v", err)
		}
	}
	prefs := aiSaveConfig(map[string]any{"enabled": true, "api_key": "local", "base_url": "http://127.0.0.1", "model": "mock"})
	// Simulate a restored old installation with saved configuration but no identity.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := initDB(cfg); err != nil {
		t.Fatal(err)
	}
	id := aiUserID()
	if id <= 0 || id == human {
		t.Fatal("existing normal member adopted or no bot")
	}
	bot := aiUser()
	if asStr(bot["password_hash"]) != "" || usernameRe.MatchString(asStr(bot["username"])) {
		t.Fatal("human-login identity")
	}
	// Persisted rooms can refer to the AI ID; it remains stable through saves and restarts.
	if err := ensureConfiguredAIUser(prefs); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := initDB(cfg); err != nil {
		t.Fatal(err)
	}
	if id != aiUserID() || asInt(queryMap("SELECT COUNT(*) AS c FROM users WHERE is_ai=1")["c"]) != 1 {
		t.Fatal("bot duplicated/replaced")
	}
}
