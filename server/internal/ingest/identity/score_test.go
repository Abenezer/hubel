package identity

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTINExactIsHardLink covers the hard-match row: an exact TIN always links,
// regardless of every other signal.
func TestTINExactIsHardLink(t *testing.T) {
	score, decision := Score(Features{TINMatch: true}, Thresholds{})
	assert.Equal(t, 1.0, score)
	assert.Equal(t, DecisionLink, decision)

	score, decision = Score(Features{TINMatch: true, NameSimilarity: 0.1, TINMismatch: false}, DefaultThresholds())
	assert.Equal(t, 1.0, score)
	assert.Equal(t, DecisionLink, decision)
}

// TestTINMismatchIsHardReject covers the hard-reject row: when both sides have a
// TIN and they differ, no amount of other evidence may link the pair.
func TestTINMismatchIsHardReject(t *testing.T) {
	f := Features{
		TINMismatch:    true,
		PhoneExact:     true,
		DomainExact:    true,
		NameSimilarity: 1.0,
		SameCity:       true,
		SameCategory:   true,
	}
	score, decision := Score(f, Thresholds{})
	assert.Equal(t, 0.0, score)
	assert.Equal(t, DecisionReject, decision)

	// A contradictory pair of flags must not silently become a link.
	score, decision = Score(Features{TINMatch: true, TINMismatch: true}, Thresholds{})
	assert.Equal(t, 0.0, score)
	assert.Equal(t, DecisionReject, decision)
}

// TestPhoneDomainAndNameAutoLinks covers auto-link on the non-TIN path. Spec
// weights: phone 0.45 + strong name 0.25 + city 0.10 + domain 0.30 = 1.10,
// clamped to 1. A domain (or TIN) is what pushes a pair over the auto-link
// threshold; phone + strong name + city alone is 0.80 and stays in review.
func TestPhoneDomainAndNameAutoLinks(t *testing.T) {
	score, decision := Score(Features{
		PhoneExact:     true,
		DomainExact:    true,
		NameSimilarity: 0.92,
		SameCity:       true,
	}, Thresholds{})
	require.InDelta(t, 1.0, score, 1e-9)
	assert.Equal(t, DecisionLink, decision)
}

// TestPhoneAndStrongNameIsReview pins the §10.5 weights against the corrected
// prose: phone 0.45 + strong name 0.25 + city 0.10 = 0.80, which is review, not
// link. A shared phone and a strong name are not enough to auto-merge.
func TestPhoneAndStrongNameIsReview(t *testing.T) {
	score, decision := Score(Features{
		PhoneExact:     true,
		NameSimilarity: 0.92,
		SameCity:       true,
	}, Thresholds{})
	require.InDelta(t, 0.80, score, 1e-9)
	assert.Equal(t, DecisionReview, decision)

	// The same pair at the name band edge is still exactly 0.80.
	score, decision = Score(Features{
		PhoneExact:     true,
		NameSimilarity: 0.85,
		SameCity:       true,
	}, DefaultThresholds())
	require.InDelta(t, 0.80, score, 1e-9)
	assert.Equal(t, DecisionReview, decision)
}

// TestNameOnlyNeverLinks covers the guarantee that name evidence alone can
// never reach even the review threshold: 0.25 + 0.10 + 0.05 = 0.40.
func TestNameOnlyNeverLinks(t *testing.T) {
	f := Features{NameSimilarity: 1.0, SameCity: true, SameCategory: true}
	score, decision := Score(f, Thresholds{})
	require.InDelta(t, 0.40, score, 1e-9)
	assert.Equal(t, DecisionNew, decision)

	// Even with an exact phone, a name below the 0.60 evidence bar contributes
	// nothing, so the pair stays out of the link band.
	score, decision = Score(Features{NameSimilarity: 0.50, PhoneExact: true, SameCity: true}, Thresholds{})
	require.InDelta(t, 0.10, score, 1e-9)
	assert.Equal(t, DecisionNew, decision)
}

// TestMiddleBandReviews covers 0.70 <= score < 0.90.
func TestMiddleBandReviews(t *testing.T) {
	// domain 0.30 + strong name 0.25 + city 0.10 + category 0.05 = 0.70.
	score, decision := Score(Features{
		DomainExact:    true,
		NameSimilarity: 0.90,
		SameCity:       true,
		SameCategory:   true,
	}, Thresholds{})
	require.InDelta(t, 0.70, score, 1e-9)
	assert.Equal(t, DecisionReview, decision)

	// domain 0.30 + strong name 0.25 + city 0.10 = 0.65, below review.
	score, decision = Score(Features{
		DomainExact:    true,
		NameSimilarity: 0.90,
		SameCity:       true,
	}, Thresholds{})
	require.InDelta(t, 0.65, score, 1e-9)
	assert.Equal(t, DecisionNew, decision)

	// Strong name 0.25 + phone 0.45 (name >= 0.60) + city 0.10 + category 0.05
	// = 0.85, inside the review band.
	score, decision = Score(Features{
		PhoneExact:     true,
		NameSimilarity: 0.86,
		SameCity:       true,
		SameCategory:   true,
	}, Thresholds{})
	require.InDelta(t, 0.85, score, 1e-9)
	assert.Equal(t, DecisionReview, decision)
}

// TestPhoneWithoutNameEvidenceDoesNotCount covers the phone gate: the +0.45
// contribution only applies when name similarity is at least 0.60.
func TestPhoneWithoutNameEvidenceDoesNotCount(t *testing.T) {
	score, decision := Score(Features{
		PhoneExact:     true,
		NameSimilarity: 0.59,
		SameCity:       true,
		SameCategory:   true,
	}, Thresholds{})
	require.InDelta(t, 0.15, score, 1e-9)
	assert.Equal(t, DecisionNew, decision)

	// At exactly 0.60 the phone evidence counts.
	score, decision = Score(Features{PhoneExact: true, NameSimilarity: 0.60}, Thresholds{})
	require.InDelta(t, 0.45, score, 1e-9)
	assert.Equal(t, DecisionNew, decision)
}

// TestScoreWeights pins every row of the §10.5 scoring table.
func TestScoreWeights(t *testing.T) {
	tests := []struct {
		name string
		f    Features
		want float64
	}{
		{name: "phone only with evidence", f: Features{PhoneExact: true, NameSimilarity: 0.60}, want: 0.45},
		{name: "domain only", f: Features{DomainExact: true}, want: 0.30},
		{name: "strong name", f: Features{NameSimilarity: 0.85}, want: 0.25},
		{name: "medium name", f: Features{NameSimilarity: 0.70}, want: 0.15},
		{name: "weak name", f: Features{NameSimilarity: 0.69}, want: 0},
		{name: "city only", f: Features{SameCity: true}, want: 0.10},
		{name: "category only", f: Features{SameCategory: true}, want: 0.05},
		{
			name: "all signals clamp at one",
			f: Features{
				PhoneExact:     true,
				DomainExact:    true,
				NameSimilarity: 0.95,
				SameCity:       true,
				SameCategory:   true,
			},
			want: 1.0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			score, _ := Score(tt.f, Thresholds{})
			require.InDelta(t, tt.want, score, 1e-9)
		})
	}
}

// TestThresholdsArePassedIn covers configured thresholds and the zero-value
// fallback to the documented defaults.
func TestThresholdsArePassedIn(t *testing.T) {
	// domain 0.30 + medium name 0.15 = 0.45.
	f := Features{DomainExact: true, NameSimilarity: 0.75}

	_, decision := Score(f, Thresholds{})
	assert.Equal(t, DecisionNew, decision)

	_, decision = Score(f, Thresholds{AutoLink: 0.40, Review: 0.20})
	assert.Equal(t, DecisionLink, decision)

	_, decision = Score(f, Thresholds{AutoLink: 0.50, Review: 0.40})
	assert.Equal(t, DecisionReview, decision)

	_, decision = Score(f, Thresholds{AutoLink: 0.44, Review: 0.40})
	assert.Equal(t, DecisionLink, decision)

	// Exactly at each boundary is inclusive (0.25 is exactly representable).
	exact := Features{NameSimilarity: 0.90}
	_, decision = Score(exact, Thresholds{AutoLink: 0.26, Review: 0.25})
	assert.Equal(t, DecisionReview, decision)

	_, decision = Score(exact, Thresholds{AutoLink: 0.25, Review: 0.24})
	assert.Equal(t, DecisionLink, decision)

	assert.Equal(t, Thresholds{AutoLink: 0.90, Review: 0.70}, DefaultThresholds())
}

// TestScoreBoundaries verifies the default band edges.
func TestScoreBoundaries(t *testing.T) {
	// phone 0.45 + domain 0.30 + medium name 0.15 = 0.90 -> link.
	_, decision := Score(Features{
		PhoneExact:     true,
		DomainExact:    true,
		NameSimilarity: 0.75,
	}, DefaultThresholds())
	assert.Equal(t, DecisionLink, decision)

	// phone 0.45 + strong name 0.25 + city 0.10 + category 0.05 = 0.85 -> review.
	_, decision = Score(Features{
		PhoneExact:     true,
		NameSimilarity: 0.86,
		SameCity:       true,
		SameCategory:   true,
	}, DefaultThresholds())
	assert.Equal(t, DecisionReview, decision)
}
