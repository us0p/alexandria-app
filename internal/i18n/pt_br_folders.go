package i18n

// ptBRFolders holds the Regras de exclusão copy: the "Pastas estudadas"
// card of Configurações (until the editor de regras replaces it) and the
// chip on excluded Notes.
func ptBRFolders() Catalog {
	return Catalog{
		"folders.title":           "Pastas estudadas",
		"folders.lede":            "Desmarque as pastas com notas que não são suas, como textos copiados. Desmarcar escreve uma Regra de exclusão; as notas continuam visíveis, mas não viram perguntas.",
		"folders.tree":            "Pastas da Biblioteca",
		"folders.notes.one":       "{count} nota",
		"folders.notes.other":     "{count} notas",
		"folders.retire.one":      "{count} Afirmação será aposentada",
		"folders.retire.other":    "{count} Afirmações serão aposentadas",
		"folders.inherited":       "excluída com a pasta de cima",
		"folders.empty":           "A Biblioteca ainda não tem pastas com notas.",
		"folders.hint":            "Ao marcar de novo, as Afirmações voltam com o histórico.",
		"folders.save":            "Salvar pastas",
		"folders.saved":           "Pastas estudadas salvas.",
		"folders.save_error":      "Não consegui salvar as pastas: {err}",
		"folders.unavailable":     "Abra uma Biblioteca para escolher as pastas estudadas.",
		"exclusion.chip":          "excluída",
		"exclusion.chip_title":    "Uma Regra de exclusão exclui esta nota: ela continua aqui, mas não gera Afirmações.",
		"claims.excluded_by_rule": "Uma Regra de exclusão exclui esta nota, então ela não gera Afirmações. Mude as regras em Configurações para estudá-la.",

		"continuity.reason_excluded": "uma Regra de exclusão excluiu a nota",

		"help.exclusion.title": "Regra de exclusão",
		"help.exclusion.text":  "Uma linha, no formato do .gitignore, que nomeia pastas ou arquivos da Biblioteca que você tira dos estudos. As notas excluídas continuam legíveis, mas não geram Afirmações nem perguntas, e as Afirmações que existiam são aposentadas até nenhuma regra excluí-las.",
	}
}
