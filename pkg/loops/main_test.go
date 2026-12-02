package loops

import (
	"os"
	"testing"

	"github.com/LosFurina/tmuxatlas/pkg/aiaccounts"
)

// Tests never start a real CLI to check a login: a profile with a
// credentials file is connected, unless its file says "logged-out".
func TestMain(m *testing.M) {
	accountStatusCheck = func(s *aiaccounts.Store, p aiaccounts.Profile) string {
		dir, err := s.Dir(p)
		if err != nil || !hasLocalAuthFile(dir, p.Provider) {
			return aiaccounts.StatusNotLoggedIn
		}
		if _, err := os.Stat(dir + "/config/logged-out"); err == nil {
			return aiaccounts.StatusNotLoggedIn
		}
		return aiaccounts.StatusConnected
	}
	os.Exit(m.Run())
}
