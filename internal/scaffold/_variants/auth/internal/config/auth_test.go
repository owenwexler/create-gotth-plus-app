package config

import (
	"strings"
	"testing"
)

// signInSettings are the settings sign-in adds to a production environment (see production in
// config_test.go).
var signInSettings = map[string]string{
	"BaseURL": "https://example.com",
	// cgpa:if password
	"SMTPHost": "smtp.example.com",
	"MailFrom": "app@example.com",
	// cgpa:end
	// cgpa:if google
	"GoogleClientID":     "id",
	"GoogleClientSecret": "secret",
	// cgpa:end
	// cgpa:if github
	"GitHubClientID":     "id",
	"GitHubClientSecret": "secret",
	// cgpa:end
	// cgpa:if apple
	"AppleClientID":       "com.example.web",
	"AppleTeamID":         "TEAM123",
	"AppleKeyID":          "KEY123",
	"ApplePrivateKeyFile": "/run/secrets/AuthKey.p8",
	// cgpa:end
	// cgpa:if supabase
	"SupabaseURL":            "https://abc.supabase.co",
	"SupabasePublishableKey": "sb_publishable_test",
	// cgpa:end
	// cgpa:if oidc
	"OIDCIssuerURL":    "https://example.authkit.app",
	"OIDCClientID":     "id",
	"OIDCClientSecret": "secret",
	// cgpa:end
}

// TestProductionNeedsSignInSettings: production refuses to start without each sign-in setting,
// rather than failing at the first sign-in.
func TestProductionNeedsSignInSettings(t *testing.T) {
	if _, err := parse(production(nil)); err != nil {
		t.Fatalf("complete settings: %v", err)
	}
	for key := range signInSettings {
		t.Run("without "+key, func(t *testing.T) {
			_, err := parse(production(map[string]string{key: ""}))
			if err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("error = %v, want one naming %s", err, key)
			}
		})
	}
	t.Run("http BaseURL", func(t *testing.T) {
		_, err := parse(production(map[string]string{"BaseURL": "http://example.com"}))
		if err == nil || !strings.Contains(err.Error(), "BaseURL") {
			t.Errorf("error = %v, want one naming BaseURL", err)
		}
	})
}
