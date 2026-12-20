package config

import "testing"

func TestValidateRequiresSecretsOutsideDevelopment(t *testing.T) {
	const strong = "0123456789abcdef0123456789abcdef-private"
	cases := []struct {
		name    string
		env     string
		secret  string
		bot     string
		wantErr bool
	}{
		{"development allows defaults", "development", devJWTSecret, "", false},
		{"production with dev secret", "production", devJWTSecret, "1:bot", true},
		{"production with example secret", "production", exampleJWTSecret, "1:bot", true},
		{"production with short secret", "production", "short", "1:bot", true},
		{"production without bot token", "production", strong, "", true},
		{"production configured", "production", strong, "1:bot", false},
		{"staging is not development", "staging", devJWTSecret, "1:bot", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &Config{}
			c.App.Environment = tc.env
			c.JWT.SecretKey = tc.secret
			c.Telegram.BotToken = tc.bot
			if err := c.Validate(); (err != nil) != tc.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
