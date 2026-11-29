package progress

// MaxTopicLevel is the top Topic Level.
const MaxTopicLevel = 5

// MinClaimsForMaxLevel is how many active Claims a Topic needs before it
// can reach MaxTopicLevel: a Topic of three Mature Claims is not mastered.
const MinClaimsForMaxLevel = 20

// TopicLevelThresholds are the shares of a Topic's active Claims, in
// percent, that must be Mature Claims to reach levels 1 to 5. Level 1 is
// also the floor: every Topic is at least level 1.
var TopicLevelThresholds = [MaxTopicLevel]int{20, 40, 60, 80, 100}

// TopicLevel is the Topic Level of a Topic with claims active Claims, of
// which mature are Mature Claims: the highest level whose threshold the
// share of Mature Claims meets, at least 1. MaxTopicLevel also needs
// MinClaimsForMaxLevel Claims. Adding a Note adds Claims that are not
// Mature yet, so it can lower the level.
func TopicLevel(claims, mature int) int {
	if claims <= 0 {
		return 1
	}
	mature = min(max(mature, 0), claims)
	level := 1
	for i, pct := range TopicLevelThresholds {
		// Exact integer arithmetic: mature/claims >= pct/100.
		if mature*100 >= claims*pct {
			level = i + 1
		}
	}
	if level == MaxTopicLevel && claims < MinClaimsForMaxLevel {
		level = MaxTopicLevel - 1
	}
	return level
}

// NextTopicLevelMature is how many Mature Claims a Topic with claims active
// Claims needs for the level above level, or 0 at the top (or when the top
// needs more Claims rather than more Mature ones).
func NextTopicLevelMature(claims, level int) int {
	if level >= MaxTopicLevel || claims <= 0 {
		return 0
	}
	if level+1 == MaxTopicLevel && claims < MinClaimsForMaxLevel {
		return 0
	}
	pct := TopicLevelThresholds[level] // the threshold of level+1
	return (claims*pct + 99) / 100
}
