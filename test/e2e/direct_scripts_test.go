//go:build e2e

package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestE2E_DirectScriptAuth runs the shared client against the actual, isolated
// BNPL process. It never uses an external account, database, or gateway.
func TestE2E_DirectScriptAuth(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getenv("BNPL_RUN_DIRECT_SCRIPT_SMOKE") != "1" {
		t.Skip("direct scripting smoke requires Linux and BNPL_RUN_DIRECT_SCRIPT_SMOKE=1")
	}

	root, err := repositoryRoot()
	require.NoError(t, err)

	t.Setenv("PYTHONPATH", filepath.Join(root, "scripts", "test"))
	t.Setenv("BNPL_BASE_URL", e2eBaseURL)
	t.Setenv("BNPL_MERCHANT_SUBJECT_ID", "10000000-0000-4000-8000-000000000001")
	t.Setenv("BNPL_MERCHANT_TENANT_ID", "10000000-0000-4000-8000-000000000002")
	t.Setenv("BNPL_MERCHANT_CONTEXT_ID", "10000000-0000-4000-8000-000000000003")
	t.Setenv("BNPL_EXTERNAL_MERCHANT_ID", "10000000-0000-4000-8000-000000000004")
	t.Setenv("BNPL_MERCHANT_OUTLET_SCOPE", "SELECTED_OUTLETS")
	t.Setenv("BNPL_MERCHANT_OUTLET_IDS", "[]")

	const smoke = `
import os
from lib.merchant_flow import FlowError, FlowSession

session = FlowSession(os.environ["BNPL_BASE_URL"], non_interactive=True, verbose=False)
# The direct client uses an explicit loopback HTTP origin. This suite
# already owns and verifies the isolated application through TestMain.
assert session.request("GET", "/healthz/live")[0] == 200
assert session.request("GET", "/api/v1/merchant", statuses=(401,))[0] == 401
assert session.request("GET", "/api/v1/merchant", actor="merchant", statuses=(404,))[0] == 404
assert session.request("GET", "/api/v1/merchant/participation/status", actor="merchant", statuses=(403,))[0] == 403
# The direct-script contract intentionally no longer accepts a PID
# override. Invalid origins must be rejected at construction, before I/O.
for invalid in ("http://192.0.2.1:7080", "https://127.0.0.1:7080",
                "http://127.0.0.1:7080/api", "http://user@127.0.0.1:7080"):
    try:
        FlowSession(invalid, non_interactive=True, verbose=False)
    except FlowError as error:
        assert "direct HTTP" in str(error)
    else:
        raise AssertionError("an invalid direct origin was accepted")
print("Direct BNPL: anonymous, actor, and scope boundaries verified")
`
	cmd := exec.CommandContext(t.Context(), "python3", "-B", "-c", smoke)
	cmd.Dir = t.TempDir()
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", output)
	require.Contains(t, string(output), "boundaries verified")

	// Exercise a shipped wrapper from an unrelated directory. The explicit
	// process origin wins over the example override, and IDs come from the file.
	t.Setenv("BNPL_FLOW_STATE_FILE", "")
	const settings = "BNPL_BASE_URL=http://127.0.0.1:1\n" +
		"BNPL_ADMIN_SUBJECT_ID=10000000-0000-4000-8000-000000000005\n" +
		"BNPL_ADMIN_TENANT_ID=10000000-0000-4000-8000-000000000002\n" +
		"BNPL_ADMIN_CONTEXT_ID=10000000-0000-4000-8000-000000000003\n"
	require.NoError(t, os.WriteFile(filepath.Join(cmd.Dir, "fixture.env"), []byte(settings), 0o600))
	wrapper := filepath.Join(root, "scripts", "test", "customer-credit", "run_customer_credit_flow.sh")
	groupCmd := exec.CommandContext(
		t.Context(),
		wrapper,
		"--env-file",
		"fixture.env",
		"--non-interactive",
		"groups",
	)
	groupCmd.Dir = cmd.Dir
	output, err = groupCmd.CombinedOutput()
	require.NoError(t, err, "%s", output)
	require.Contains(t, string(output), "PASS HTTP 200")
}
