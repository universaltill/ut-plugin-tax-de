package fiskaltrust

// ClassifyState decodes the low 32 bits ("global flags", gggg_gggg of
// CCCC_vlll_gggg_gggg) of ReceiptResponse.ftState [swagger ReceiptResponse
// .ftState]. It returns the Result reason code and the Health warning code;
// both are "" when the queue is healthy (global flags == 0). The local flags
// (bits 32..43) and the country/version are ignored.
//
// [U] The swagger does not define the flag meanings; they are the middleware
// reference's global flags as read in the design (v2 cloud unverified):
// 0x01 out of service, 0x02 SCU/TSE failed ("failed mode"), 0x08 late-signing
// mode, 0x100 SCU switch, 0xEEEE_EEEE / 0xFFFF_FFFF not fiscalised. Any other
// non-zero value is treated as not-ok too (fail safe), never as signed.
func ClassifyState(state uint64) (reason, warning string) {
	g := state & ftStateGlobalMask
	switch {
	case g == 0:
		return "", ""
	case g == 0xEEEE_EEEE || g == 0xFFFF_FFFF:
		// checked first: these sentinels contain the 0x02 and 0x08 bits.
		return "ft_not_fiscalised", "not_fiscalised"
	case g&0x02 != 0:
		return "ft_failed_mode", "failed_mode"
	case g&0x01 != 0:
		return "ft_queue_stopped", "queue_stopped"
	case g&0x100 != 0:
		return "ft_scu_switch", "scu_switch"
	case g&0x08 != 0:
		return "ft_late_signing_state", "late_signing_state"
	}
	return "ft_state_unknown", "state_unknown"
}
