package cmd

import (
	"os"
	"testing"

	"github.com/spf13/viper"
)

// setAPIURLFlag simulates the CLI flag as pflag/cobra actually track it:
// Changed is only true when the user explicitly passed --api-url, which is
// what gives the flag priority over env vars in viper's precedence order.
func setAPIURLFlag(t *testing.T, value string, userPassed bool) {
	t.Helper()
	f := rootCmd.PersistentFlags().Lookup("api-url")
	if err := f.Value.Set(value); err != nil {
		t.Fatalf("failed to set api-url flag: %v", err)
	}
	f.Changed = userPassed
}

// TestAPIURLPrecedence exercises the same initConfig() path Execute() runs,
// since Part 3's status/config commands depend on APIURL() resolving
// correctly across flag > env > default.
func TestAPIURLPrecedence(t *testing.T) {
	// viper.Reset() wipes the flag binding too (it's only done once, in
	// init(), for the real process lifetime), so each subtest below rebinds
	// it right after resetting — that's a test-isolation artifact, not
	// something initConfig() itself needs to do.
	rebind := func() {
		_ = viper.BindPFlag("api_url", rootCmd.PersistentFlags().Lookup("api-url"))
	}

	t.Cleanup(func() {
		viper.Reset()
		os.Unsetenv("SPOTUSAGE_API_URL")
		setAPIURLFlag(t, defaultAPIURL, false)
		rebind()
	})

	t.Run("default when nothing set", func(t *testing.T) {
		viper.Reset()
		setAPIURLFlag(t, defaultAPIURL, false)
		rebind()
		initConfig()

		if got := APIURL(); got != defaultAPIURL {
			t.Errorf("APIURL() = %q, want default %q", got, defaultAPIURL)
		}
	})

	t.Run("env overrides default when flag not passed", func(t *testing.T) {
		viper.Reset()
		os.Setenv("SPOTUSAGE_API_URL", "http://envtest:9999")
		setAPIURLFlag(t, defaultAPIURL, false)
		rebind()
		initConfig()

		if got, want := APIURL(), "http://envtest:9999"; got != want {
			t.Errorf("APIURL() = %q, want env override %q", got, want)
		}
	})

	t.Run("explicit flag overrides env", func(t *testing.T) {
		viper.Reset()
		os.Setenv("SPOTUSAGE_API_URL", "http://envtest:9999")
		setAPIURLFlag(t, "http://flagtest:1234", true)
		rebind()
		initConfig()

		if got, want := APIURL(), "http://flagtest:1234"; got != want {
			t.Errorf("APIURL() = %q, want flag override %q", got, want)
		}
	})
}
