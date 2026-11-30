package clicreds

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/volcengine/volcengine-go-sdk/volcengine/volcengineerr"
)

// iamRoleModeSpellings lists every profile mode value that must select the IAM
// role mode: the documented name, the legacy name kept for existing CLI
// profiles, and case/whitespace variants.
var iamRoleModeSpellings = []string{
	"iamrole", "IamRole", " IAMROLE ",
	"ramrolearn", "RamRoleArn",
}

func TestNormalizeMode(t *testing.T) {
	for _, mode := range iamRoleModeSpellings {
		if got := normalizeMode(mode); got != modeIamRole {
			t.Errorf("normalizeMode(%q) = %q, want %q", mode, got, modeIamRole)
		}
	}
	for mode, want := range map[string]string{
		"":              "",
		"AK":            modeAK,
		" sso ":         modeSSO,
		"OIDC":          modeOIDC,
		"EcsRole":       modeEcsRole,
		"console-login": modeConsoleLogin,
		"iamroletrn":    "iamroletrn",
	} {
		if got := normalizeMode(mode); got != want {
			t.Errorf("normalizeMode(%q) = %q, want %q", mode, got, want)
		}
	}
}

// Every spelling must reach the IAM role validation, which runs before any
// STS request, and report the same error code with the documented mode name.
func TestRetrieve_IamRoleMode_AllSpellingsValidateRequiredFields(t *testing.T) {
	complete := map[string]interface{}{
		"access-key": "AK",
		"secret-key": "SK",
		"role-name":  "TestRole",
		"account-id": "12345678",
	}
	cases := []struct {
		missing string
		code    string
	}{
		{"access-key", "CliConfigAccessKey"},
		{"secret-key", "CliConfigSecretKey"},
		{"role-name", "CliConfigRoleNameMissing"},
		{"account-id", "CliConfigAccountIDMissing"},
	}
	for _, mode := range iamRoleModeSpellings {
		for _, c := range cases {
			profile := map[string]interface{}{"mode": mode}
			for k, v := range complete {
				if k != c.missing {
					profile[k] = v
				}
			}
			configPath := writeTempConfig(t, t.TempDir(), map[string]interface{}{
				"current":  "role",
				"profiles": map[string]interface{}{"role": profile},
			})

			_, err := NewCliProvider(configPath, "role").Retrieve()
			if err == nil {
				t.Fatalf("mode %q without %s: expected error", mode, c.missing)
			}
			aerr, ok := err.(volcengineerr.Error)
			if !ok {
				t.Fatalf("mode %q without %s: error type %T, want volcengineerr.Error", mode, c.missing, err)
			}
			if aerr.Code() != c.code {
				t.Errorf("mode %q without %s: code = %q, want %q", mode, c.missing, aerr.Code(), c.code)
			}
			want := c.missing + " (required for iamrole mode)"
			if !strings.Contains(aerr.Message(), want) {
				t.Errorf("mode %q without %s: message %q does not contain %q", mode, c.missing, aerr.Message(), want)
			}
		}
	}
}

// The provider built for an IAM role profile must call STS AssumeRole for
// trn:iam::<account-id>:role/<role-name> with the profile's source credentials.
func TestNewIamRoleProvider_AssumesRoleAgainstMockSTS(t *testing.T) {
	var gotAction, gotRoleTrn, gotAuth, gotToken string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAction = r.URL.Query().Get("Action")
		gotRoleTrn = r.URL.Query().Get("RoleTrn")
		gotAuth = r.Header.Get("Authorization")
		gotToken = r.Header.Get("X-Security-Token")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ResponseMetadata": map[string]interface{}{"RequestId": "req", "Action": "AssumeRole", "Service": "sts"},
			"Result": map[string]interface{}{
				"Credentials": map[string]interface{}{
					"AccessKeyId":     "TMP_AK",
					"SecretAccessKey": "TMP_SK",
					"SessionToken":    "TMP_TOKEN",
				},
			},
		})
	}))
	defer server.Close()

	sp, err := newIamRoleProvider(&cliProfile{
		Mode:         "iamrole",
		AccessKey:    "SRC_AK",
		SecretKey:    "SRC_SK",
		SessionToken: "SRC_TOKEN",
		RoleName:     "TestRole",
		AccountId:    "12345678",
		DisableSSL:   true,
	}, "role", "config.json")
	if err != nil {
		t.Fatalf("newIamRoleProvider: %v", err)
	}
	if sp.Region != defaultRegion || sp.Schema != "http" || sp.DurationSeconds != 3600 {
		t.Fatalf("unexpected STS settings: region=%q schema=%q duration=%d", sp.Region, sp.Schema, sp.DurationSeconds)
	}
	sp.Host = strings.TrimPrefix(server.URL, "http://")

	v, err := sp.Retrieve()
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if gotAction != "AssumeRole" {
		t.Errorf("Action = %q, want AssumeRole", gotAction)
	}
	if gotRoleTrn != "trn:iam::12345678:role/TestRole" {
		t.Errorf("RoleTrn = %q, want trn:iam::12345678:role/TestRole", gotRoleTrn)
	}
	if !strings.Contains(gotAuth, "Credential=SRC_AK/") {
		t.Errorf("request was not signed with the profile access key: %q", gotAuth)
	}
	if gotToken != "SRC_TOKEN" {
		t.Errorf("X-Security-Token = %q, want SRC_TOKEN", gotToken)
	}
	if v.AccessKeyID != "TMP_AK" || v.SecretAccessKey != "TMP_SK" || v.SessionToken != "TMP_TOKEN" {
		t.Errorf("unexpected assumed credentials: %+v", v)
	}
}

// iamroletrn was never released and must not be accepted as a mode name.
func TestRetrieve_IamRoleTrnModeIsUnsupported(t *testing.T) {
	configPath := writeTempConfig(t, t.TempDir(), map[string]interface{}{
		"current": "role",
		"profiles": map[string]interface{}{
			"role": map[string]interface{}{
				"mode":       "iamroletrn",
				"access-key": "AK",
				"secret-key": "SK",
				"role-name":  "TestRole",
				"account-id": "12345678",
			},
		},
	})
	_, err := NewCliProvider(configPath, "role").Retrieve()
	if err == nil || !strings.Contains(err.Error(), "unsupported mode") {
		t.Fatalf("expected unsupported mode error for iamroletrn, got %v", err)
	}
}
