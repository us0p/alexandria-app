package i18n

// ptBRFolders holds the Ignored Folders: the "Pastas estudadas" card of
// Configurações and the chip on ignored Notes.
func ptBRFolders() Catalog {
	return Catalog{
		"folders.title":         "Pastas estudadas",
		"folders.lede":          "Desmarque as pastas com notas que não são suas, como textos copiados. Elas continuam visíveis, mas não viram perguntas.",
		"folders.tree":          "Pastas da Biblioteca",
		"folders.notes.one":     "{count} nota",
		"folders.notes.other":   "{count} notas",
		"folders.retire.one":    "{count} Afirmação será aposentada",
		"folders.retire.other":  "{count} Afirmações serão aposentadas",
		"folders.inherited":     "ignorada com a pasta de cima",
		"folders.empty":         "A Biblioteca ainda não tem pastas com notas.",
		"folders.hint":          "Ao marcar de novo, as Afirmações voltam com o histórico.",
		"folders.save":          "Salvar pastas",
		"folders.saved":         "Pastas estudadas salvas.",
		"folders.save_error":    "Não consegui salvar as pastas: {err}",
		"folders.unavailable":   "Abra uma Biblioteca para escolher as pastas estudadas.",
		"folders.ignored_chip":  "ignorada",
		"folders.ignored_title": "Esta nota está numa pasta ignorada: continua aqui, mas não gera Afirmações.",
		"claims.ignored":        "Esta nota está numa pasta ignorada, então não gera Afirmações. Marque a pasta de novo em Configurações para estudá-la.",

		"continuity.reason_ignored": "a pasta foi ignorada",

		"help.ignored.title": "Pasta ignorada",
		"help.ignored.text":  "Uma pasta da Biblioteca que você tira dos estudos. As notas dela continuam legíveis, mas não geram Afirmações nem perguntas, e as Afirmações que existiam são aposentadas até você marcar a pasta de novo.",
	}
}
