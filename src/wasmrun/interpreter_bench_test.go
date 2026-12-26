package wasmrun_test

// What one signed sale costs in wazero's INTERPRETER, which is what an
// Android till runs (it has no compiler engine; core's sign budget is 10 s
// per sale). The network is the ftstub, so this is the plugin's own time only.
//
//	go test ./src/wasmrun -run '^$' -bench Interpreter -benchtime 30x
//
// On a device, where there is no go tool, build the test binary and the module
// on a desktop and name the module:
//
//	CGO_ENABLED=0 GOOS=android GOARCH=arm64 go test -c -o wasmrun.test ./src/wasmrun
//	UT_BENCH_WASM=plugin.wasm ./wasmrun.test -test.run '^$' -test.bench Interpreter -test.benchtime 30x
//
// UT_BENCH_REF_WASM may name a second plugin that answers charge.policy.ask
// (ut-plugin-tax-uk is the one timed on real devices in ut-docs
// architecture/wasm-runtime.md): its time tells how fast this device is.

import (
	"context"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust/ftstub"
)

const chargePolicyAsk = `{"type":"charge.policy.ask","payload":{}}`

func benchInterpreter(b *testing.B, wasm []byte, event, want string, newHost func() *stubHost) {
	b.Helper()
	ctx := context.Background()
	// The settings of core's newPluginRuntime (internal/plugins).
	cfg := wazero.NewRuntimeConfigInterpreter().WithCloseOnContextDone(true).WithMemoryLimitPages(1024)
	took := make([]time.Duration, 0, b.N)
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		// A runtime per round: the host module is bound to one stub.
		r := wazero.NewRuntimeWithConfig(ctx, cfg)
		wasi_snapshot_preview1.MustInstantiate(ctx, r)
		h := newHost()
		if err := h.register(ctx, r); err != nil {
			b.Fatal(err)
		}
		mod, err := r.CompileModule(ctx, wasm)
		if err != nil {
			b.Fatal(err)
		}
		var out strings.Builder
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		b.StartTimer()
		start := time.Now()
		_, err = r.InstantiateModule(cctx, mod, wazero.NewModuleConfig().
			WithStdin(strings.NewReader(event)).WithStdout(&out).WithArgs("plugin.wasm"))
		took = append(took, time.Since(start))
		b.StopTimer()
		cancel()
		if err != nil && !strings.Contains(err.Error(), "exit_code(0)") {
			b.Fatal(err)
		}
		if !strings.Contains(out.String(), want) {
			b.Fatalf("answer %q, want %s", out.String(), want)
		}
		_ = r.Close(ctx)
		b.StartTimer()
	}
	b.StopTimer()
	sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
	ms := func(q float64) float64 {
		return float64(took[int(q*float64(len(took)-1)+0.5)].Microseconds()) / 1000
	}
	b.ReportMetric(ms(0.5), "p50-ms")
	b.ReportMetric(ms(0.95), "p95-ms")
	b.ReportMetric(ms(1), "max-ms")
}

func BenchmarkInterpreter(b *testing.B) {
	path := os.Getenv("UT_BENCH_WASM")
	if path == "" {
		b.Skip("UT_BENCH_WASM names no plugin.wasm (scripts/build.sh writes bin/plugin.wasm)")
	}
	wasm, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("sale_signed", func(b *testing.B) {
		benchInterpreter(b, wasm, signAskEvent, `"approved"`, func() *stubHost {
			return ftHost(ftstub.New(ftBox, ftToken), ftRecord("sandbox"))
		})
	})
	// The slowest path: sale, start receipt, the same sale again.
	b.Run("first_sale_with_start_receipt", func(b *testing.B) {
		benchInterpreter(b, wasm, signAskEvent, `"approved"`, func() *stubHost {
			stub := ftstub.New(ftBox, ftToken)
			stub.SetOutOfService(true)
			return ftHost(stub, ftRecord("sandbox"))
		})
	})
	b.Run("charge_policy", func(b *testing.B) {
		benchInterpreter(b, wasm, chargePolicyAsk, `{`, func() *stubHost { return configuredHost(nil) })
	})
	ref := os.Getenv("UT_BENCH_REF_WASM")
	if ref == "" {
		return
	}
	refWasm, err := os.ReadFile(ref)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("reference_charge_policy", func(b *testing.B) {
		benchInterpreter(b, refWasm, chargePolicyAsk, `{`, func() *stubHost { return configuredHost(nil) })
	})
}
