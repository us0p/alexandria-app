package i18n

// ptBRFocus holds the Focus on "Hoje" and the Focus Session: its setup and
// its screens.
func ptBRFocus() Catalog {
	return Catalog{
		"term.focus":         "Foco",
		"term.focus_session": "Sessão de foco",

		"focus.none":         "Sem foco: a Revisão diária traz tudo o que está devido.",
		"focus.edit":         "Editar",
		"focus.clear":        "Limpar",
		"focus.remove":       "Remover {name} do foco",
		"focus.in":           "No foco",
		"focus.out":          "Fora do foco",
		"focus.counts":       "{in} de {total} perguntas para hoje estão no foco. As outras {out} continuam esperando.",
		"focus.counts_all":   "Todas as {total} perguntas para hoje estão no foco.",
		"focus.saved":        "Foco salvo.",
		"focus.cleared":      "Foco limpo.",
		"focus.save_error":   "Não foi possível salvar o foco: {err}",
		"focus.unavailable":  "Abra uma Biblioteca para escolher o foco.",
		"focus.picker_title": "Escolher o foco",
		"focus.picker_lede":  "A Revisão diária pergunta só as devidas dos Tópicos e das notas escolhidos. As outras continuam devidas.",
		"focus.topics":       "Tópicos",
		"focus.notes":        "Notas",
		"focus.search":       "Buscar",
		"focus.no_topics":    "Nenhum Tópico na Biblioteca.",
		"focus.no_notes":     "Nenhuma Nota na Biblioteca.",
		"focus.save":         "Salvar foco",
		"focus.cancel":       "Cancelar",

		"focus.session_open":     "Sessão de foco…",
		"focus.session_continue": "Continuar sessão de foco",
		"focus.session_lede":     "Uma sessão feita de propósito: as devidas primeiro, depois as já vistas em que você está mais fraco, e novas para completar.",
		"focus.selection":        "Tópicos e notas",
		"focus.selection_hint":   "Sem nada marcado, a sessão usa a Biblioteca inteira.",
		"focus.size":             "Tamanho",
		"focus.size_n":           "{count} perguntas",
		"focus.preview":          "{count} perguntas: {due} devidas, {seen} já vistas, {new} novas",
		"focus.preview_note":     "As novas não contam no limite diário de Afirmações novas. A sessão rende 1 XP por pergunta e conta para a Sequência.",
		"focus.preview_nothing":  "Não há nada para estudar com essa seleção.",
		"focus.preview_error":    "Não foi possível montar a prévia.",
		"focus.start":            "Começar",
		"focus.preparing":        "Preparando a sessão…",
		"focus.nothing":          "Não há nada para estudar com essa seleção: nenhuma pergunta devida, já vista ou nova.",
		"focus.bad_size":         "Uma sessão de foco tem 10, 20 ou 30 perguntas.",
		"focus.prepare_error":    "Não foi possível preparar a sessão: {reason}",
		"focus.session_done":     "Sessão de foco concluída",
		"focus.session_xp":       "{xp} XP nesta sessão",
		"focus.session_rate_ask": "Avaliar as perguntas desta sessão?",
	}
}
