package fiskaltrust_test

import (
	"testing"

	"github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust"
)

func TestClassifyState(t *testing.T) {
	cases := []struct {
		state           uint64
		reason, warning string
	}{
		{0x4445_2000_0000_0000, "", ""},
		{0x4445_2000_0000_0002, "ft_failed_mode", "failed_mode"},
		{0x4445_2000_0000_0001, "ft_queue_stopped", "queue_stopped"},
		{0x4445_2000_0000_0100, "ft_scu_switch", "scu_switch"},
		{0x4445_2000_0000_0008, "ft_late_signing_state", "late_signing_state"},
		{0x4445_2000_EEEE_EEEE, "ft_not_fiscalised", "not_fiscalised"},
		{0x4445_2000_FFFF_FFFF, "ft_not_fiscalised", "not_fiscalised"},
		// 0xEEEEEEEE contains the failed-mode and late-signing bits: the sentinel wins
		{0x0000_0000_EEEE_EEEE, "ft_not_fiscalised", "not_fiscalised"},
		// failed mode wins over a later-listed flag
		{0x4445_2000_0000_000A, "ft_failed_mode", "failed_mode"},
		// local flags (bits 32..43) do not matter, unknown global bit does
		{0x4445_2000_0000_0000 | 0x0000_0001_0000_0000, "", ""},
		{0x4445_2000_0001_0000, "ft_state_unknown", "state_unknown"},
	}
	for _, c := range cases {
		r, w := fiskaltrust.ClassifyState(c.state)
		if r != c.reason || w != c.warning {
			t.Errorf("%#x -> %q/%q, want %q/%q", c.state, r, w, c.reason, c.warning)
		}
	}
}
