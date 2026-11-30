package defaults

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"os"
	"strings"

	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials"
	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials/clicreds"
)

// Credential selection sources reported in CredentialSelection.Source.
const (
	CredentialSourceExplicit         = "explicit"
	CredentialSourceCurrent          = "current"
	CredentialSourceEnvVolcengine    = "env:VOLCENGINE_PROFILE"
	CredentialSourceEnvVolcstack     = "env:VOLCSTACK_PROFILE"
	CredentialSourceDefaultChain     = "default-chain"
	disableDefaultCredentialsEnvName = "VOLCENGINE_DISABLE_DEFAULT_CREDENTIALS"
)

// CliOrDefaultOptions configures NewCliOrDefaultCredentials.
type CliOrDefaultOptions struct {
	// ConfigPath is the CLI config file used to select the profile and to build
	// the CLI provider. Empty means VOLCENGINE_CLI_CONFIG_FILE, then
	// ~/.volcengine/config.json (same as clicreds.NewCliProvider).
	ConfigPath string
	// SelectionConfigPath, when non-empty, is the config file read to select
	// the profile instead of ConfigPath; the CLI provider still uses ConfigPath.
	// For tools such as ve that select profiles from their own fixed config
	// file while leaving the provider's path resolution to the SDK.
	SelectionConfigPath string
	// Profile is an explicitly requested profile (e.g. from a --profile flag).
	// It is trimmed; when non-empty it must exist in the config.
	Profile string
	// Persist makes console-login / SSO profiles write refreshed tokens back to
	// the shared token cache (clicreds.NewPersistentCliProvider). Intended for
	// CLI tools such as ve. The default (false) refreshes in memory only.
	Persist bool
}

// CredentialSelection describes which credential source was selected.
type CredentialSelection struct {
	// ProfileName is the selected CLI profile; empty when DefaultChain is true.
	ProfileName string
	// Source is one of the CredentialSource* constants.
	Source string
	// ConfigPath is the config file that was read to select the profile.
	ConfigPath string
	// DefaultChain is true when no CLI profile was selected.
	DefaultChain bool
	// CliProvider is the provider for the selected profile; nil when
	// DefaultChain is true. Use it e.g. for LastPersistError.
	CliProvider *clicreds.CliProvider
}

type cliSelectionConfig struct {
	Current  string               `json:"current"`
	Profiles map[string]*struct{} `json:"profiles"`
}

// SelectCliProfile resolves which CLI profile NewCliOrDefaultCredentials
// would use, without creating providers and without checking
// VOLCENGINE_DISABLE_DEFAULT_CREDENTIALS. The returned CliProvider is nil.
//
// Selection order (same as ve):
//  1. opts.Profile (trimmed). It must exist, otherwise the error
//     `profile "<name>" not found` is returned.
//  2. config "current", else VOLCENGINE_PROFILE, else VOLCSTACK_PROFILE. Only
//     the first non-empty name is considered; if it does not exist in the
//     config, no profile is selected (no error).
//
// A missing, unreadable, empty or malformed config file is treated as having
// no profiles, matching ve (which ignores a config it cannot load).
func SelectCliProfile(opts CliOrDefaultOptions) (*CredentialSelection, error) {
	configPath := opts.SelectionConfigPath
	if configPath == "" {
		configPath = clicreds.ResolveCliConfigPath(opts.ConfigPath)
	}
	cfg := loadCliSelectionConfig(configPath)

	if name := strings.TrimSpace(opts.Profile); name != "" {
		if !cfg.hasProfile(name) {
			return nil, fmt.Errorf("profile %q not found", name)
		}
		return &CredentialSelection{ProfileName: name, Source: CredentialSourceExplicit, ConfigPath: configPath}, nil
	}

	name, source := cfg.Current, CredentialSourceCurrent
	if name == "" {
		if name = os.Getenv("VOLCENGINE_PROFILE"); name != "" {
			source = CredentialSourceEnvVolcengine
		} else if name = os.Getenv("VOLCSTACK_PROFILE"); name != "" {
			source = CredentialSourceEnvVolcstack
		}
	}
	if name != "" && cfg.hasProfile(name) {
		return &CredentialSelection{ProfileName: name, Source: source, ConfigPath: configPath}, nil
	}
	return &CredentialSelection{Source: CredentialSourceDefaultChain, ConfigPath: configPath, DefaultChain: true}, nil
}

// NewCliOrDefaultCredentials returns credentials from the selected CLI profile
// (see SelectCliProfile), or from the SDK default credential chain when no
// profile is selected.
//
// A selected profile is passed to the CLI provider explicitly, so environment
// variables (VOLCENGINE_PROFILE, VOLCENGINE_ACCESS_KEY, ...) never override it.
// When no profile is selected and VOLCENGINE_DISABLE_DEFAULT_CREDENTIALS is
// "true", an error is returned instead of using the default chain.
func NewCliOrDefaultCredentials(opts CliOrDefaultOptions) (*credentials.Credentials, *CredentialSelection, error) {
	sel, err := SelectCliProfile(opts)
	if err != nil {
		return nil, nil, err
	}
	if sel.DefaultChain {
		if os.Getenv(disableDefaultCredentialsEnvName) == "true" {
			return nil, sel, fmt.Errorf("no profile configured and default credential chain is disabled (%s=true)", disableDefaultCredentialsEnvName)
		}
		return NewDefaultCredentialProvider(), sel, nil
	}
	if opts.Persist {
		sel.CliProvider = clicreds.NewPersistentCliProvider(opts.ConfigPath, sel.ProfileName)
	} else {
		sel.CliProvider = clicreds.NewCliProvider(opts.ConfigPath, sel.ProfileName)
	}
	return credentials.NewExpireAbleCredentials(sel.CliProvider), sel, nil
}

func loadCliSelectionConfig(path string) *cliSelectionConfig {
	cfg := &cliSelectionConfig{}
	data, err := ioutil.ReadFile(path)
	if err != nil || json.Unmarshal(data, cfg) != nil {
		return &cliSelectionConfig{}
	}
	return cfg
}

func (c *cliSelectionConfig) hasProfile(name string) bool {
	return c.Profiles[name] != nil
}
