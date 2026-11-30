package i18n

// ptBRFixes holds the Warning fixes: the "Sugerir correção" actions on
// Avisos, their notices and the reasons of the Note Edits they propose.
func ptBRFixes() Catalog {
	return Catalog{
		"edits.kind_fix_duplicate_id": "Corrigir id repetido",
		"edits.kind_add_title":        "Adicionar título",
		"edits.kind_add_topics":       "Adicionar Tópicos",
		"edits.kind_fix_type":         "Corrigir tipo",
		"edits.kind_fix_frontmatter":  "Reparar frontmatter",

		// Reasons written by the app (no LLM involved, or the model gave none).
		"fix.reason_missing_id":    "Adiciona o id {id} ao frontmatter.",
		"fix.reason_duplicate_id":  "Dá a esta nota o id {id}: o id {old} também é de {keeper}, que fica com ele.",
		"fix.reason_title_heading": "Adiciona o título \"{title}\", tirado do primeiro cabeçalho da nota.",
		"fix.reason_title_file":    "Adiciona o título \"{title}\", tirado do nome do arquivo.",
		"fix.reason_topics":        "Adiciona os Tópicos {topics}.",
		"fix.reason_type_set":      "Troca o tipo desconhecido por {type}.",
		"fix.reason_type_remove":   "Remove o campo type, que não é um tipo válido.",
		"fix.reason_frontmatter":   "Repara o frontmatter mantendo todas as chaves e valores que dá.",

		// Groups on Avisos.
		"fix.group.missing-title":       "Sem título",
		"fix.group.missing-topics":      "Sem Tópicos",
		"fix.group.invalid-frontmatter": "Frontmatter inválido",
		"fix.group.duplicate-id":        "Id repetido",
		"fix.group.unreadable":          "Arquivo ilegível",
		"fix.group.missing-id":          "Sem id",
		"fix.group.unknown-type":        "Tipo desconhecido",
		"fix.lede":                      "Pontos em que uma nota não segue o formato que o app espera. A correção sugerida vai para Mudanças pendentes: nada é escrito antes de você aprovar.",
		"fix.suggest":                   "Sugerir correção",
		"fix.suggest_all":               "Sugerir para todos ({count})",
		"fix.pending":                   "✓ Em Mudanças pendentes",
		"fix.keeps":                     "Fica com o id",
		"fix.busy":                      "Pensando…",
		"fix.no_auto":                   "Sem correção automática: só a explicação.",

		// Notices.
		"fix.proposed":             "Correção proposta para {path}. Ela espera em Mudanças pendentes.",
		"fix.already_pending":      "{path} já está em Mudanças pendentes.",
		"fix.keeps_id":             "Esta nota fica com o id. As outras notas que o repetem recebem ids novos.",
		"fix.gone":                 "A nota mudou desde a última Verificação e já não tem este aviso. Verifique a Biblioteca de novo.",
		"fix.no_fix":               "Este aviso não tem correção automática.",
		"fix.no_change":            "O modelo não encontrou o que mudar nesta nota.",
		"fix.cannot_repair":        "Não deu para reparar o frontmatter sem adivinhar. Edite-o à mão.",
		"fix.frontmatter_first":    "O frontmatter desta nota é inválido: repare-o primeiro.",
		"fix.unsafe":               "A correção mudaria mais do que o previsto, então não foi proposta.",
		"fix.read_error":           "Não foi possível ler a nota.",
		"fix.batch_proposed.one":   "{count} correção proposta",
		"fix.batch_proposed.other": "{count} correções propostas",
		"fix.batch_pending.one":    "{count} já estava em Mudanças pendentes",
		"fix.batch_pending.other":  "{count} já estavam em Mudanças pendentes",
		"fix.batch_skipped.one":    "{count} sem correção possível",
		"fix.batch_skipped.other":  "{count} sem correção possível",
		"fix.batch_summary":        "{parts}. Elas esperam em Mudanças pendentes.",
		"fix.batch_error":          "{parts}. Parou por um erro: {err}",
		"fix.batch_none":           "Nada a propor: toda nota deste grupo já está em Mudanças pendentes ou não tem correção.",
	}
}
