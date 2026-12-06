package i18n

// enReject holds "Reject…" on the edits of the Change Review.
func enReject() Catalog {
	return Catalog{
		"edits.reject":              "Reject…",
		"edits.reject_label":        "Why reject? (optional)",
		"edits.reject_ask":          "Reject and ask for another",
		"edits.reject_drop":         "Just discard",
		"edits.reject_hint":         "With a reason, the model proposes a new change that shows up here in place of this one.",
		"edits.reject_hint_plain":   "This change is not written by the model: it can only be discarded.",
		"edits.rejected":            "Change rejected and discarded.",
		"edits.rejected_replaced":   "Change rejected. The model proposed another in its place.",
		"edits.reject_needs_reason": "Write the reason to ask the model for another change, or use Just discard.",
		"edits.reject_gone":         "This change no longer waits for review (it was written, is in conflict or was already discarded).",
		"edits.reject_none":         "Change rejected. The model found no other change to propose.",
		"edits.reject_stale":        "Change rejected, but the note changed since the Claim was extracted: scan the Library again.",
		"edits.reject_error":        "Could not reject the change: {err}",
		"edits.reject_ask_failed":   "Change rejected, but the model could not be asked for another: {err}",
	}
}
