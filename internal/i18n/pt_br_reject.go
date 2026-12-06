package i18n

// ptBRReject holds "Recusar…" on the edits of the Change Review.
func ptBRReject() Catalog {
	return Catalog{
		"edits.reject":              "Recusar…",
		"edits.reject_label":        "Por que recusar? (opcional)",
		"edits.reject_ask":          "Recusar e pedir outra",
		"edits.reject_drop":         "Só descartar",
		"edits.reject_hint":         "Com motivo, a IA propõe uma nova mudança que aparece aqui no lugar desta.",
		"edits.reject_hint_plain":   "Esta mudança não é escrita pela IA: ela só pode ser descartada.",
		"edits.rejected":            "Mudança recusada e descartada.",
		"edits.rejected_replaced":   "Mudança recusada. A IA propôs outra no lugar dela.",
		"edits.reject_needs_reason": "Escreva o motivo para pedir outra mudança à IA, ou use Só descartar.",
		"edits.reject_gone":         "Esta mudança já não espera revisão (foi escrita, está em conflito ou já foi descartada).",
		"edits.reject_none":         "Mudança recusada. A IA não encontrou outra mudança a propor.",
		"edits.reject_stale":        "Mudança recusada, mas a nota mudou desde que a Afirmação foi extraída: verifique a Biblioteca de novo.",
		"edits.reject_error":        "Não foi possível recusar a mudança: {err}",
		"edits.reject_ask_failed":   "Mudança recusada, mas não foi possível pedir outra à IA: {err}",
	}
}
