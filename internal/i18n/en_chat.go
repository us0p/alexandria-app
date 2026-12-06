package i18n

// enChat mirrors ptBRChat.
func enChat() Catalog {
	return Catalog{
		"term.conversation": "Conversation",

		"usage.purpose.question_chat": "Talking about Questions",

		"review.chat":    "Talk about it",
		"panel.tab_chat": "Conversation",

		"chat.label":              "Conversation with the AI",
		"chat.log":                "Messages",
		"chat.empty":              "Ask what is still open about this Question or the Note. The AI sees the Question, your answer, the Correction, the Claim and the Note's passage.",
		"chat.input_label":        "Your message",
		"chat.input_hint":         "Ask about this Question or the Note…",
		"chat.send":               "Send",
		"chat.who_user":           "You",
		"chat.who_ai":             "AI",
		"chat.thinking":           "The AI is thinking…",
		"chat.sources":            "Sources",
		"chat.no_search":          "This model has no web search; the answer uses only the Note and the Claim.",
		"chat.answer_no_search":   "No web search: this answer uses only the Note and the Claim.",
		"chat.error":              "The AI did not answer: {detail}",
		"chat.unanswered":         "The last message has not been answered yet.",
		"chat.retry":              "Try again",
		"chat.unavailable":        "No model is set up, so the conversation can only be read.",
		"chat.save_doubt":         "Save conversation as a Doubt",
		"chat.doubt_saved":        "Conversation saved as a Doubt.",
		"chat.doubt_exists":       "This conversation is already a Doubt.",
		"chat.doubt_link":         "See it in Doubts",
		"chat.open":               "Talk about it",
		"chat.open_doubt":         "Talk about this Doubt",
		"chat.empty_message":      "Write a message before sending.",
		"chat.busy":               "The AI has not finished the previous answer.",
		"chat.write_error":        "The message could not be sent. What you typed is still here.",
		"chat.gone":               "This conversation no longer exists.",
		"chat.save_empty":         "Write a message before saving the conversation.",
		"chat.save_error":         "The conversation could not be saved as a Doubt.",
		"chat.unavailable_screen": "Conversations are not available in this Library.",
	}
}
