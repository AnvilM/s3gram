package config

import (
	"strings"
	"testing"
)

// setValidEnv sets every variable that Load requires, with a working token.
func setValidEnv(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"LOG_LEVEL":                  "info",
		"LOG_FORMAT":                 "json",
		"TGPOOL_LISTEN_ADDR":         ":8082",
		"TGPOOL_READ_HEADER_TIMEOUT": "10s",
		"TGPOOL_BOT_TOKENS":          "123456:secret",
		"TGPOOL_DATA_CHATS":          "-1000000000001",
		"TGPOOL_CONTROL_CHAT":        "-1000000000002",
	} {
		t.Setenv(k, v)
	}
}

func TestLoadValid(t *testing.T) {
	setValidEnv(t)
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(c.Telegram.BotIDs) != 1 || c.Telegram.BotIDs[0] != 123456 {
		t.Fatalf("bot ids = %v, want [123456]", c.Telegram.BotIDs)
	}
	if c.Telegram.ControlBotID != 123456 {
		t.Fatalf("control bot id = %d, want the first bot", c.Telegram.ControlBotID)
	}
}

// A placeholder token stops the service whatever the log settings are.
func TestLoadRejectsPlaceholderToken(t *testing.T) {
	for _, level := range []string{"debug", "info"} {
		setValidEnv(t)
		t.Setenv("LOG_LEVEL", level)
		t.Setenv("TGPOOL_BOT_TOKENS", "CHANGE_ME")
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), "CHANGE_ME") {
			t.Fatalf("log level %s: err = %v, want a CHANGE_ME error", level, err)
		}
	}
}

// An error about a token never quotes the token.
func TestLoadErrorDoesNotQuoteToken(t *testing.T) {
	setValidEnv(t)
	t.Setenv("TGPOOL_BOT_TOKENS", "not-a-token-secret")
	_, err := Load()
	if err == nil {
		t.Fatal("Load accepted a malformed token")
	}
	if strings.Contains(err.Error(), "not-a-token-secret") {
		t.Fatalf("error quotes the token: %v", err)
	}
}

func TestLoadRequiresTelegramVariables(t *testing.T) {
	setValidEnv(t)
	t.Setenv("TGPOOL_BOT_TOKENS", "")
	if _, err := Load(); err == nil {
		t.Fatal("Load succeeded without bot tokens")
	}
}
