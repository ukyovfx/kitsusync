package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/naoina/toml"
)

func TestReadFromPathRejectsDirectoryWithSafeDiagnostic(t *testing.T) {
	dir := t.TempDir()
	_, err := ReadFromPath(dir)
	if err == nil || !strings.Contains(err.Error(), "configured path is a directory") {
		t.Fatalf("expected directory diagnostic, got %v", err)
	}
}

func TestReadFromPathIgnoresUnknownKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf.toml")
	const content = "" +
		"[kitsu]\n" +
		"hostname = \"http://kitsu.invalid\"\n" +
		"removedLegacyKey = \"gone-in-struct\"\n" +
		"\n" +
		"[discord]\n" +
		"useThreads = true\n" +
		"embedsPerRequests = 10\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := ReadFromPath(path)
	if err != nil {
		t.Fatalf("conf.toml with unknown keys should load, got %v", err)
	}
	if loaded.Kitsu.Hostname != "http://kitsu.invalid" {
		t.Fatalf("known keys should still decode, got hostname %q", loaded.Kitsu.Hostname)
	}
	if loaded.Discord.EmbedsPerRequests != 10 {
		t.Fatalf("known keys should still decode, got embedsPerRequests %d", loaded.Discord.EmbedsPerRequests)
	}
}

// ReadFromPath ignores unknown keys, so a typo or a key removed from Config
// would silently rot in conf.toml.example. Decode the shipped example strictly
// (MissingField collects instead of ignoring) and require zero unknown keys.
func TestConfExampleHasNoUnknownKeys(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "conf.toml.example"))
	if err != nil {
		t.Fatal(err)
	}
	var unknown []string
	tomlCfg := toml.DefaultConfig
	tomlCfg.MissingField = func(typ reflect.Type, key string) error {
		unknown = append(unknown, typ.String()+"."+key)
		return nil
	}
	var config Config
	if err := tomlCfg.NewDecoder(strings.NewReader(expandEnvBraces(string(raw)))).Decode(&config); err != nil {
		t.Fatalf("conf.toml.example does not parse: %v", err)
	}
	if len(unknown) > 0 {
		t.Fatalf("conf.toml.example has keys that Config does not define: %v", unknown)
	}
}

func TestReadFromPathExpandsEnvironmentWithoutPersistingValues(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf.toml")
	if err := os.WriteFile(path, []byte("[kitsu]\nhostname = \"${TEST_CONFIG_HOST}\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_CONFIG_HOST", "http://kitsu.invalid")
	loaded, err := ReadFromPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Kitsu.Hostname != "http://kitsu.invalid" {
		t.Fatalf("expected expanded hostname, got %q", loaded.Kitsu.Hostname)
	}
}

func TestDeliveryPayloadRetentionDefaultsCanBeConfiguredOrDisabled(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf.toml")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := ReadFromPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Notification.DeliveryPayloadRetentionDays != defaultDeliveryPayloadRetentionDays {
		t.Fatalf("unset retention = %d, want default %d", loaded.Notification.DeliveryPayloadRetentionDays, defaultDeliveryPayloadRetentionDays)
	}

	if err := os.WriteFile(path, []byte("[notification]\ndeliveryPayloadRetentionDays = 60\n"), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err = ReadFromPath(path)
	if err != nil || loaded.Notification.DeliveryPayloadRetentionDays != 60 {
		t.Fatalf("configured retention = %d, err=%v; want 60", loaded.Notification.DeliveryPayloadRetentionDays, err)
	}
	for _, issue := range loaded.Validate() {
		if strings.Contains(issue, "notification.deliveryPayloadRetentionDays") {
			t.Fatalf("valid retention configuration rejected: %v", issue)
		}
	}

	if err := os.WriteFile(path, []byte("[notification]\ndeliveryPayloadRetentionDays = 0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err = ReadFromPath(path)
	if err != nil || loaded.Notification.DeliveryPayloadRetentionDays != 0 {
		t.Fatalf("zero retention should disable redaction: value=%d err=%v", loaded.Notification.DeliveryPayloadRetentionDays, err)
	}
}

func TestDeliveryPayloadRetentionRejectsOutOfRangeValues(t *testing.T) {
	for _, days := range []int{-1, maxDeliveryPayloadRetentionDays + 1} {
		config := Config{}
		config.Notification.DeliveryPayloadRetentionDays = days
		issues := strings.Join(config.Validate(), "\n")
		if !strings.Contains(issues, "notification.deliveryPayloadRetentionDays must be between 0 and") {
			t.Fatalf("retention %d should be rejected, got %q", days, issues)
		}
	}
}

func TestValidateAcceptsPositiveDiscordBatchAndRateValues(t *testing.T) {
	config := Config{}
	config.Discord.EmbedsPerRequests = 10
	config.Discord.RequestsPerMinute = 30

	for _, issue := range config.Validate() {
		if strings.Contains(issue, "discord.embedsPerRequests") || strings.Contains(issue, "discord.requestsPerMinute") {
			t.Fatalf("positive values should not produce divisor/rate issue: %v", issue)
		}
	}
}

func TestPollIntervalUsesExplicitSecondsWithinSafeRange(t *testing.T) {
	config := Config{}
	config.Kitsu.PollIntervalSeconds = 10
	if got := config.PollIntervalSeconds(); got != 10 || config.PollInterval().Seconds() != 10 {
		t.Fatalf("explicit poll interval = %d/%s, want 10 seconds", got, config.PollInterval())
	}
	for _, value := range []int{1, 61, -1} {
		config := Config{}
		config.Kitsu.PollIntervalSeconds = value
		if len(config.Validate()) == 0 {
			t.Fatalf("poll interval %d should be rejected", value)
		}
	}
}

func TestPollIntervalPreservesLegacyMinuteSemantics(t *testing.T) {
	config := Config{}
	config.Kitsu.RequestInterval = 1
	if got := config.PollIntervalSeconds(); got != 60 || config.PollInterval().Seconds() != 60 {
		t.Fatalf("legacy requestInterval = %d/%s, want 60 seconds", got, config.PollInterval())
	}
}

func TestPollIntervalDefaultsToTenSecondsWhenUnset(t *testing.T) {
	if got := (Config{}).PollIntervalSeconds(); got != 10 {
		t.Fatalf("unset poll interval = %d, want 10 seconds", got)
	}
}
