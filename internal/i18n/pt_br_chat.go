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
	}
}
