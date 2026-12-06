package i18n

// ptBRChat holds the conversation with the model about a Question: the
// "Conversar" button on the Correction, the "Conversa" tab of the side panel
// and the same thread on a Doubt.
func ptBRChat() Catalog {
	return Catalog{
		"term.conversation": "Conversa",

		"usage.purpose.question_chat": "Conversar sobre perguntas",

		"review.chat":    "Conversar",
		"panel.tab_chat": "Conversa",

		"chat.label":              "Conversa com a IA",
		"chat.log":                "Mensagens",
		"chat.empty":              "Pergunte o que ficou em aberto sobre esta pergunta ou sobre a nota. A IA vê a pergunta, a sua resposta, a correção, a Afirmação e o trecho da nota.",
		"chat.input_label":        "Sua mensagem",
		"chat.input_hint":         "Pergunte sobre esta pergunta ou a nota…",
		"chat.send":               "Enviar",
		"chat.who_user":           "Você",
		"chat.who_ai":             "IA",
		"chat.thinking":           "A IA está pensando…",
		"chat.sources":            "Fontes",
		"chat.no_search":          "Este modelo não tem acesso à busca na web; a resposta usa só a nota e a Afirmação.",
		"chat.answer_no_search":   "Sem busca na web: esta resposta usa só a nota e a Afirmação.",
		"chat.error":              "A IA não respondeu: {detail}",
		"chat.unanswered":         "A última mensagem ainda não foi respondida.",
		"chat.retry":              "Tentar de novo",
		"chat.unavailable":        "Nenhum modelo está configurado, então a conversa só pode ser lida.",
		"chat.save_doubt":         "Salvar conversa como dúvida",
		"chat.doubt_saved":        "Conversa salva como dúvida.",
		"chat.doubt_exists":       "Esta conversa já é uma dúvida.",
		"chat.doubt_link":         "Ver em Dúvidas",
		"chat.open":               "Conversar",
		"chat.open_doubt":         "Conversar sobre esta dúvida",
		"chat.empty_message":      "Escreva uma mensagem antes de enviar.",
		"chat.busy":               "A IA ainda não terminou a resposta anterior.",
		"chat.write_error":        "Não foi possível enviar a mensagem. O que você digitou continua aqui.",
		"chat.gone":               "Esta conversa não existe mais.",
		"chat.save_empty":         "Escreva uma mensagem antes de salvar a conversa.",
		"chat.save_error":         "Não foi possível salvar a conversa como dúvida.",
		"chat.unavailable_screen": "Conversas não estão disponíveis nesta Biblioteca.",

		// A change to the Note proposed from the conversation (T15).
		"usage.purpose.note_change_from_chat": "Mudanças na nota pedidas na conversa",
		"edits.kind_chat":                     "Mudança da conversa",

		"chat.edit_ask":            "Pedir mudança na nota",
		"chat.edit_instruction":    "O que mudar (opcional)",
		"chat.edit_instruction_ph": "Deixe em branco para a IA propor a partir da conversa.",
		"chat.edit_ask_submit":     "Pedir a mudança",
		"chat.edit_title":          "Mudança proposta na nota",
		"chat.edit_your_request":   "Seu pedido: {text}",
		"chat.edit_thinking":       "A IA está preparando a mudança na nota…",
		"chat.edit_error":          "A IA não propôs a mudança: {detail}",
		"chat.edit_nothing":        "A IA não viu o que mudar na nota a partir da conversa. Diga o que mudar e tente de novo.",
		"chat.edit_too_long":       "A nota é longa demais para propor uma mudança a partir da conversa.",
		"chat.edit_retry":          "Tentar de novo",
		"chat.edit_approve":        "Aprovar",
		"chat.edit_stays":          "Se você não decidir, a mudança espera em Mudanças pendentes.",
		"chat.edit_reject_hint":    "Com motivo, a IA propõe outra mudança no lugar desta.",
		"chat.edit_pending":        "Já há uma mudança proposta para esta nota: aprove ou recuse antes de pedir outra.",
		"chat.edit_applied":        "Mudança aplicada na nota.",
		"chat.edit_conflict":       "A nota mudou desde a proposta, então a mudança virou um conflito e nada foi escrito.",
		"chat.edit_conflict_link":  "Ver em Conflitos",
		"chat.edit_gone":           "Esta mudança não espera mais uma decisão.",
		"chat.edit_rejected":       "Mudança recusada.",
		"chat.edit_rejected_ask":   "Mudança recusada; a IA está propondo outra.",
		"chat.edit_no_note":        "Esta conversa não tem uma nota para mudar.",
		"chat.edit_write_error":    "Não foi possível pedir ou decidir a mudança na nota.",
	}
}
