package resolver

import (
	"slices"
	"strings"

	"github.com/braedonsaunders/ether/internal/core"
	"github.com/braedonsaunders/ether/internal/releaseparse"
	"github.com/braedonsaunders/ether/internal/releasepolicy"
)

// coverageOptions is what preferLanguageCoverage keeps from the request
// besides the languages it counts.
type coverageOptions struct {
	// first is ranking's first wanted language. It differs from the
	// viewer's own when a profile sets one.
	first          string
	preferOriginal bool
	// codec is a video codec the client asked for.
	codec      string
	backingOff bool // every Usenet provider is backing off
}

// applyLanguageCoverage is preferLanguageCoverage for one request. It
// returns cands unchanged when resolver.combinedVersions is off.
func (s *Service) applyLanguageCoverage(req core.ResolveRequest, profile core.QualityProfile, cands []candidate, pinID string) []candidate {
	langs := s.combinedLanguages(profile, req.User)
	if len(langs) == 0 {
		return cands
	}
	original := titleOriginalLanguage(req.Title)
	opts := coverageOptions{
		preferOriginal: original != "" && releasepolicy.PrefersOriginalAudio(profile, req.User),
		codec:          req.PreferVideoCodec,
		backingOff:     s.usenetBackingOff(),
	}
	if wanted := normalizeWantedLanguages(wantedAudio(profile, req.User, s.catalogLanguage())); len(wanted) > 0 {
		opts.first = wanted[0]
	}
	return s.preferLanguageCoverage(cands, langs, original, pinID, opts)
}

// preferLanguageCoverage puts, among releases of one resolution that are
// equally acceptable, the one with the most of langs first. Candidates only
// trade the places their own group already holds, so resolutions never
// swap. The pinned release stays put and ties keep their rank. It returns a
// new slice and records each candidate's coverage, so that later
// equivalence checks do not swap in a release with fewer languages.
func (s *Service) preferLanguageCoverage(ordered []candidate, langs []string, original, pinID string, opts coverageOptions) []candidate {
	out := slices.Clone(ordered)
	// Failover moves a torrent just found uncached behind the rest, so it
	// trades places only with others like it.
	uncached := make(map[string]bool)
	for i := range out {
		out[i].coverage = s.languageCoverage(out[i].rel, langs, original, opts.first)
		uncached[out[i].rel.ID] = s.recentlyUncachedTorrent(out[i].rel)
	}
	grouped := make([]bool, len(out))
	for i := range out {
		if grouped[i] || (pinID != "" && out[i].rel.ID == pinID) {
			continue
		}
		slots := []int{i}
		members := []candidate{out[i]}
		for j := i + 1; j < len(out); j++ {
			if grouped[j] || (pinID != "" && out[j].rel.ID == pinID) ||
				uncached[out[i].rel.ID] != uncached[out[j].rel.ID] || !sameCoverageGroup(out[i], out[j], opts) {
				continue
			}
			grouped[j] = true
			slots = append(slots, j)
			members = append(members, out[j])
		}
		slices.SortStableFunc(members, func(a, b candidate) int { return b.coverage - a.coverage })
		for n, slot := range slots {
			out[slot] = members[n]
		}
	}
	return out
}

// sameCoverageGroup reports releases that may trade places for language
// coverage: one resolution and cut, and equally acceptable to the profile
// and device.
//
// trackPreference mostly records whether the first wanted language is
// declared outright. Comparing it would keep a dual-language release whose
// copy of that language is only implied (MULTi.ITALIAN on an English title)
// behind a single-language one. languageCoverage ranks the first languages
// ahead of the count instead, so a release lacking one never passes a
// release that has it. A viewer who prefers original audio keeps the field:
// there it says how sure we are that the original track is present.
func sameCoverageGroup(a, b candidate, opts coverageOptions) bool {
	if !opts.preferOriginal {
		a.trackPreference, b.trackPreference = 0, 0
	}
	x, y := a.rel.Info, b.rel.Info
	if !sameDevicePreferenceBand(a, b, false) || x.ResolutionTier() != y.ResolutionTier() ||
		x.Edition != y.Edition || releaseparse.IsStereo(x.Stereo3D) != releaseparse.IsStereo(y.Stereo3D) ||
		a.videoPenalty != b.videoPenalty || a.fallback != b.fallback || a.belowScore != b.belowScore ||
		a.identityConflict != b.identityConflict || a.yearGuessed != b.yearGuessed || a.starved != b.starved {
		return false
	}
	if opts.codec != "" && strings.EqualFold(x.VideoCodec, opts.codec) != strings.EqualFold(y.VideoCodec, opts.codec) {
		return false
	}
	return !opts.backingOff || (protocolOf(a.rel) == core.ProtocolUsenet) == (protocolOf(b.rel) == core.ProtocolUsenet)
}

// languageCoverage scores rel's audio: having ranking's first language,
// then the viewer's, then how many of langs it has.
func (s *Service) languageCoverage(rel core.Release, langs []string, original, first string) int {
	// A bare MULTi does not say which languages it carries, so without a
	// probe or an indexer language it counts for none. The version label
	// still assumes the original language.
	if len(s.probedAudioLanguagesFor(rel)) == 0 && rel.SourceLanguage == "" && bareMulti(rel.Info) {
		return 0
	}
	audio := s.releaseAudioLanguages(rel, original)
	const weight = 1 << 8 // above any count of languages
	score := 0
	for _, lang := range langs {
		if languageCovered(audio, lang) {
			score++
		}
	}
	if languageCovered(audio, langs[0]) {
		score += weight
	}
	if languageCovered(audio, first) {
		score += weight * weight
	}
	return score
}

func bareMulti(info core.ReleaseInfo) bool {
	return slices.Contains(info.Languages, releaseparse.LanguageMulti) &&
		!slices.ContainsFunc(info.Languages, func(l string) bool {
			return l != "" && l != releaseparse.LanguageMulti && l != releaseparse.LanguageDual
		})
}
