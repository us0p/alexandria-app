package i18n

// ptBRReread holds the Reread column on "Hoje" and the Reread banner in the
// Note reader.
func ptBRReread() Catalog {
	return Catalog{
		"reread.lede":          "Trechos das notas ligados às perguntas que você errou.",
		"reread.count_label":   "{count} para reler",
		"reread.source_review": "Revisão diária",
		"reread.source_chal":   "Desafio {topic} nv {level}",
		"reread.day_today":     "Hoje",
		"reread.day_yesterday": "Ontem",
		"reread.date":          "{day} {month}",
		"reread.date_year":     "{day} {month} {year}",
		"reread.times":         "×{count}",
		"reread.section":       "§ {section}",
		"reread.lines":         "linhas {from}–{to}",
		"reread.line":          "linha {line}",
		"reread.month_1":       "jan",
		"reread.month_2":       "fev",
		"reread.month_3":       "mar",
		"reread.month_4":       "abr",
		"reread.month_5":       "mai",
		"reread.month_6":       "jun",
		"reread.month_7":       "jul",
		"reread.month_8":       "ago",
		"reread.month_9":       "set",
		"reread.month_10":      "out",
		"reread.month_11":      "nov",
		"reread.month_12":      "dez",
		"reread.banner":        "Para reler nesta nota",
		"reread.column":        "Para reler nesta nota · {count}",
		"reread.bar":           "Para reler · {count}",
		"reread.whole_note":    "Nota inteira",
		"reread.answered":      "Você respondeu: {response}",
		"reread.no_response":   "Você não respondeu.",
		"reread.done":          "✓ Já reli",
		"reread.stale":         "Esse trecho já saiu de Para reler.",
		"reread.mark_error":    "Não foi possível marcar agora. Tente de novo.",
		"reread.unavailable":   "Para reler não está disponível nesta Biblioteca.",
	}
}
