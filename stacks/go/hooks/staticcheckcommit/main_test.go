package staticcheckcommit

import (
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun/gitruntest"
)

func TestMain(m *testing.M) {
	gitruntest.LeaveHookRepository()
	m.Run()
}
