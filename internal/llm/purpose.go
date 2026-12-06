package llm

// Purposes name why a call was made. They are recorded in usage events, so
// the AI Cost can be broken down by what it paid for. The set is open: a new
// feature adds its own constant and sets Request.Purpose; the projection
// groups by whatever string it finds. A call without a Purpose is recorded
// as PurposeUnknown.
const (
	PurposeUnknown            = "unknown"
	PurposeClaimExtraction    = "claim_extraction"
	PurposeRevalidation       = "revalidation"
	PurposeQuestionGeneration = "question_generation"
	PurposeQuestionRewrite    = "question_rewrite"
	PurposeCorrection         = "correction"
	PurposeLinkInference      = "link_inference"
	PurposeContradiction      = "contradiction"
	PurposeNoteCorrection     = "note_correction"
	PurposeTranslation        = "translation"
	PurposeWarningFix         = "warning_fix"
	PurposeEditRegeneration   = "edit_regeneration"
	PurposeDoubtAnswer        = "doubt_answer"
	PurposeQuestionChat       = "question_chat"
	PurposeChatNoteEdit       = "note_change_from_chat"
)
