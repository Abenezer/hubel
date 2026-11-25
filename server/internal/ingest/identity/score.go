package identity

import "math"

// Scoring weights from design §10.5. They are constants, not configuration:
// only the thresholds are tunable at runtime. Do not add a weight or change one
// of these without updating the design and the stored feature breakdown.
const (
	weightPhoneExact   = 0.45
	weightDomainExact  = 0.30
	weightNameStrong   = 0.25
	weightNameMedium   = 0.15
	weightSameCity     = 0.10
	weightSameCategory = 0.05

	// phoneNameEvidence is the name similarity a pair needs before an exact
	// phone contributes anything. A shared switchboard is weak evidence on its
	// own.
	phoneNameEvidence = 0.60

	// nameStrong and nameMedium are the name-similarity band edges.
	nameStrong = 0.85
	nameMedium = 0.70

	// DefaultAutoLink and DefaultReview mirror the CRAWLER config defaults.
	DefaultAutoLink = 0.90
	DefaultReview   = 0.70
)

// Features is the evidence available for one candidate pair. The caller
// computes NameSimilarity (for example with pg_trgm) and fills the booleans
// from blocking and field comparisons.
type Features struct {
	TINMatch       bool
	TINMismatch    bool
	PhoneExact     bool
	DomainExact    bool
	NameSimilarity float64
	SameCity       bool
	SameCategory   bool
}

// Thresholds are the tunable decision bands. Zero values fall back to
// DefaultAutoLink and DefaultReview so a caller can pass Thresholds{} in tests
// and simple callers cannot accidentally link everything.
type Thresholds struct {
	AutoLink float64 // default 0.90
	Review   float64 // default 0.70
}

// DefaultThresholds returns the documented defaults.
func DefaultThresholds() Thresholds {
	return Thresholds{AutoLink: DefaultAutoLink, Review: DefaultReview}
}

func (t Thresholds) withDefaults() Thresholds {
	if t.AutoLink <= 0 {
		t.AutoLink = DefaultAutoLink
	}
	if t.Review <= 0 {
		t.Review = DefaultReview
	}
	return t
}

// Decision is the action the publisher should take for a candidate pair.
type Decision int

const (
	// DecisionNew creates a separate business; no candidate was strong enough.
	DecisionNew Decision = iota
	// DecisionReview creates a separate business and queues the pair for manual
	// review. A wrong merge is much harder to undo than a visible duplicate.
	DecisionReview
	// DecisionLink links the source record to the candidate business.
	DecisionLink
	// DecisionReject refuses the pair outright (conflicting TINs).
	DecisionReject
)

// String implements fmt.Stringer for logs and review tooling.
func (d Decision) String() string {
	switch d {
	case DecisionNew:
		return "new"
	case DecisionReview:
		return "review"
	case DecisionLink:
		return "link"
	case DecisionReject:
		return "reject"
	default:
		return "unknown"
	}
}

// Score applies the §10.5 table to one candidate pair.
//
// A conflicting TIN is a hard reject before any score is computed; an exact TIN
// is a hard link and returns 1.0. Otherwise the contributions are summed and
// clamped to 1.0, and the result is bucketed with t:
//
//	score >= t.AutoLink -> DecisionLink
//	score >= t.Review   -> DecisionReview
//	otherwise           -> DecisionNew
//
// Name evidence alone can never auto-link: the strongest name-only combination
// is a strong name, city, and category (0.40).
func Score(f Features, t Thresholds) (float64, Decision) {
	// Mismatch wins over match if a caller supplies contradictory flags: the
	// conservative answer is to refuse the pair.
	if f.TINMismatch {
		return 0, DecisionReject
	}
	if f.TINMatch {
		return 1, DecisionLink
	}

	t = t.withDefaults()
	name := clamp01(f.NameSimilarity)

	score := 0.0
	if f.PhoneExact && name >= phoneNameEvidence {
		score += weightPhoneExact
	}
	if f.DomainExact {
		score += weightDomainExact
	}
	switch {
	case name >= nameStrong:
		score += weightNameStrong
	case name >= nameMedium:
		score += weightNameMedium
	}
	if f.SameCity {
		score += weightSameCity
	}
	if f.SameCategory {
		score += weightSameCategory
	}
	if score > 1 {
		score = 1
	}

	switch {
	case score >= t.AutoLink:
		return score, DecisionLink
	case score >= t.Review:
		return score, DecisionReview
	default:
		return score, DecisionNew
	}
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
