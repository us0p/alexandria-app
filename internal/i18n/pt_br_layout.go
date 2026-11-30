package i18n

// ptBRLayout holds the app shell: the top bar, the Notes side navigation,
// the responsive panes and the one-line opening sentence of each screen.
func ptBRLayout() Catalog {
	return Catalog{
		"nav.shop":          "Loja",
		"nav.menu":          "Menu",
		"nav.notes_pending": "Há itens esperando você em Notas",
		"nav.notes_nav":     "Navegação das notas",
		"nav.group_edits":   "Edições nas notas",

		"browser.back_to_list":  "Lista",
		"browser.warnings_lede": "Pontos em que uma nota não segue o formato que o app espera. A correção sugerida vai para Mudanças pendentes; você aprova antes de o arquivo mudar.",

		"today.reread":       "Para reler",
		"today.reread_empty": "Nada para reler por enquanto.",

		"economy.shop_lede": "Gaste as Moedas que você ganha em Desafios, Conquistas e Missões do dia.",
	}
}
