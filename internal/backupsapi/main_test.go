package backupsapi

import (
	"log"
	"os"
	"testing"
	"time"
)

var CleanGitEnviron = gitEnviron

func noStores(*log.Logger) (*CertStores, bool) { return &CertStores{}, true }

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

func gitEnviron() []string {
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=/nonexistent", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "TZ=UTC"}
}
