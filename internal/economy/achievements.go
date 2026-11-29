package economy

// AchievementID names one Achievement (one tier of a tiered one).
type AchievementID string

// Group names a family of Achievements: the tiers of one milestone.
type Group string

// The Achievement groups.
const (
	GroupStreak           Group = "streak"
	GroupFirstLevel       Group = "first_level"
	GroupFirstFlawless    Group = "first_flawless"
	GroupTopicLevels      Group = "topic_levels"
	GroupImpecavel        Group = "impecavel"
	GroupFirstConnection  Group = "first_connection"
	GroupMatureClaims     Group = "mature_claims"
	GroupTopicMax         Group = "topic_max"
	GroupGapsClosed       Group = "gaps_closed"
	GroupContradiction    Group = "contradiction"
	GroupContentCorrected Group = "content_corrected"
)

// Achievement is a one-time milestone. Tiered milestones have one
// Achievement per tier, in the same Group, with growing Targets.
type Achievement struct {
	ID    AchievementID
	Group Group
	Title string
	// Detail says what unlocks it.
	Detail string
	// Target is the count the Group's measure must reach (1 for a
	// milestone that is not counted).
	Target int
	Coins  int
}

// Achievements lists every Achievement, grouped, tiers in order. None is
// secret, and none rewards volume (answers or XP): they reward
// consistency, mastery and closing Knowledge Gaps.
var Achievements = []Achievement{
	{"streak_7", GroupStreak, "Streak de 7 dias", "Mantenha o Streak por 7 dias.", 7, 25},
	{"streak_30", GroupStreak, "Streak de 30 dias", "Mantenha o Streak por 30 dias.", 30, 50},
	{"streak_100", GroupStreak, "Streak de 100 dias", "Mantenha o Streak por 100 dias.", 100, 100},
	{"streak_365", GroupStreak, "Streak de 365 dias", "Mantenha o Streak por um ano.", 365, 100},
	{"first_level", GroupFirstLevel, "Primeiro nível", "Complete um nível de Desafio.", 1, 25},
	{"first_flawless", GroupFirstFlawless, "Sem erros", "Complete um nível sem errar nenhuma pergunta (2,0×).", 1, 50},
	{"topic_levels", GroupTopicLevels, "Os três níveis", "Complete os 3 níveis de Timed Challenge de um Topic.", 1, 50},
	{"impecavel", GroupImpecavel, "Impecável", "Complete o nível 3 de um Topic sem nenhum erro.", 1, 100},
	{"first_connection", GroupFirstConnection, "Primeira conexão", "Complete um nível de Connection Challenge.", 1, 50},
	{"mature_50", GroupMatureClaims, "50 Claims maduras", "Tenha 50 Mature Claims ao mesmo tempo.", 50, 25},
	{"mature_250", GroupMatureClaims, "250 Claims maduras", "Tenha 250 Mature Claims ao mesmo tempo.", 250, 50},
	{"mature_1000", GroupMatureClaims, "1000 Claims maduras", "Tenha 1000 Mature Claims ao mesmo tempo.", 1000, 100},
	{"topic_max", GroupTopicMax, "Topic dominado", "Leve um Topic ao Topic Level máximo.", 1, 100},
	{"gaps_1", GroupGapsClosed, "Primeira lacuna fechada", "Feche uma Knowledge Gap escrevendo a nota que faltava.", 1, 50},
	{"gaps_10", GroupGapsClosed, "10 lacunas fechadas", "Feche 10 Knowledge Gaps.", 10, 50},
	{"gaps_50", GroupGapsClosed, "50 lacunas fechadas", "Feche 50 Knowledge Gaps.", 50, 100},
	{"contradiction", GroupContradiction, "Contradição resolvida", "Aprove uma Note Edit que resolve uma Contradiction.", 1, 50},
	{"content_corrected", GroupContentCorrected, "Nota corrigida", "Aprove a correção de um conteúdo errado de uma nota.", 1, 25},
}

// AchievementByID returns an Achievement.
func AchievementByID(id AchievementID) (Achievement, bool) {
	for _, a := range Achievements {
		if a.ID == id {
			return a, true
		}
	}
	return Achievement{}, false
}

// Reached returns the Achievements of group whose Target value meets, in
// tier order.
func Reached(group Group, value int) []Achievement {
	var out []Achievement
	for _, a := range Achievements {
		if a.Group == group && value >= a.Target {
			out = append(out, a)
		}
	}
	return out
}
