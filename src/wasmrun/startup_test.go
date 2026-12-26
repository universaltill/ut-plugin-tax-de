package wasmrun_test

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

// The till starts the module anew for every event, so package-level work is
// paid by each tax rate, charge policy and signing call. On an Android till
// (interpreter) three package-level regexps were most of the plugin's time.
// The Go runtime's own trace lists every package that runs an initialiser:
// no regexp engine may be in it, and ours may do no more than fill a small table.
func TestStartup_NoHeavyInitialiser(t *testing.T) {
	wasm := buildWasm(t)
	ctx := context.Background()
	r := wazero.NewRuntime(ctx)
	defer r.Close(ctx)
	wasi_snapshot_preview1.MustInstantiate(ctx, r)
	if err := configuredHost(nil).register(ctx, r); err != nil {
		t.Fatal(err)
	}
	var out, trace strings.Builder
	if _, err := r.InstantiateWithConfig(ctx, wasm, wazero.NewModuleConfig().
		WithSysNanotime().WithSysWalltime().WithEnv("GODEBUG", "inittrace=1").
		WithStdin(strings.NewReader(chargePolicyAsk)).WithStdout(&out).WithStderr(&trace)); err != nil &&
		!strings.Contains(err.Error(), "exit_code(0)") {
		t.Fatal(err)
	}
	if !strings.Contains(trace.String(), "init runtime ") {
		t.Fatalf("no start-up trace, the check below would prove nothing: %q", trace.String())
	}
	for _, line := range strings.Split(trace.String(), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[0] != "init" {
			continue
		}
		allocs, err := strconv.Atoi(f[len(f)-2])
		if err != nil {
			t.Fatalf("unreadable trace line %q", line)
		}
		if strings.HasPrefix(f[1], "regexp") || (strings.HasPrefix(f[1], "github.com/universaltill/") && allocs > 20) {
			t.Errorf("runs at every start: %s", line)
		}
	}
}
