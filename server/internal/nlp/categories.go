package nlp

import (
	"regexp"
	"strings"
)

const (
	CategorySetup            = "setup"
	CategoryTurn             = "turn"
	CategoryAction           = "action"
	CategoryGameElement      = "game_element"
	CategoryPlayerCapability = "player_capability"
	CategoryWinCondition     = "win_condition"
	CategoryScoring          = "scoring"
	CategoryMoney            = "money"
	CategoryEffect           = "effect"
	CategoryFrequency        = "frequency"
	CategoryGeneral          = "general"
)

var sectionCategoryRules = []struct {
	category string
	pattern  *regexp.Regexp
}{
	{CategorySetup, regexp.MustCompile(`mise en place|preparation|setup|set up|debut de partie|installation`)},
	{CategoryTurn, regexp.MustCompile(`tour de jeu|votre tour|son tour|a votre tour|pendant (?:votre|son|chaque) tour|au debut de (?:votre|son) tour|phase de jeu|chaque tour|during your turn|on your turn|turn sequence`)},
	{CategoryAction, regexp.MustCompile(`\bactions?\b|\beffectuer\b|\brealiser\b|\bchoisir\b|\bjouer\b|\bplacer\b|\bdeplacer\b|\bactiver\b|\bdeclencher\b|\butiliser\b|\bprendre\b|\bmove\b|\bplay\b|\bactivate\b|\bperform\b|\btake\b`)},
	{CategoryGameElement, regexp.MustCompile(`\belements?\b|\bcomposant\w*\b|\bmateriel\b|\bcartes?\b|\btuiles?\b|\bjetons?\b|\bmeeples?\b|\bplateaux?\b|\bfigurines?\b|\bressources?\b|\bpieces?\b|\bcomponents?\b|\bcards?\b|\btiles?\b|\btokens?\b|\bboard\b|\bdice\b`)},
	{CategoryPlayerCapability, regexp.MustCompile(`\bpeut\b|\bpeuvent\b|\bpouvez\b|\bdoit\b|\bdoivent\b|\bautorise\b|\binterdit\b|\bcapacite\b|\bpossibilite\b|\bcan\b|\bmay\b|\bmust\b|\ballowed\b|\bcapability\b`)},
	{CategoryWinCondition, regexp.MustCompile(`condition(?:s)? de victoire|condition(?:s)? de fin|fin de partie|gagner la partie|gagne la partie|remport(?:e|er|ent) la partie|vainqueur|win the game|game ends?|victory|defeat|lose the game`)},
	{CategoryScoring, regexp.MustCompile(`\bpoints?\b|\bscores?\b|\bmarquer\b|\bdecompte\b|points de victoire|victory points?`)},
	{CategoryMoney, regexp.MustCompile(`\bargent\b|\bpieces?\b|\bmonnaies?\b|\bpayer\b|\bpaiement\b|\bcouts?\b|\bprix\b|\bachat\b|\bacheter\b|\bvendre\b|\bvente\b|\bcredits?\b|\bor\b|\bmoney\b|\bcoins?\b|\bcosts?\b|\bpay\b|\bbuy\b|\bsell\b`)},
	{CategoryEffect, regexp.MustCompile(`\beffets?\b|\beffect\b|\bbonus\b|\bmalus\b|\bappliquer\b|\blorsque\b|\bquand\b|\bs'active\b|\btrigger(?:s|ed)?\b`)},
	{CategoryFrequency, regexp.MustCompile(`(?:une|deux|trois|[0-9]+)\s+fois\s+par\s+(?:tour|manche|partie)|\bpar tour\b|\bchaque fois\b|\bautant de fois\b|\bune seule fois\b|\bmaximum\b|\blimite\b|\bonce per turn\b|\bper turn\b|\bhow many times\b|\bhow often\b`)},
}

var questionCategoryRules = []struct {
	pattern    *regexp.Regexp
	categories []string
}{
	{
		regexp.MustCompile(`how (?:do i|to) play|comment jouer|comment se deroule|how to start`),
		[]string{CategorySetup, CategoryTurn, CategoryAction},
	},
	{
		regexp.MustCompile(`what (?:is|are) the effect|what does .+ do|effect of|quel est l'effet|quel est leffet|effet de|que fait`),
		[]string{CategoryGameElement, CategoryEffect},
	},
	{
		regexp.MustCompile(`how to win|how can i win|comment gagner|comment remporter|comment gagner la partie|how do i win`),
		[]string{CategoryWinCondition, CategoryScoring},
	},
	{
		regexp.MustCompile(`how many times|how often|combien de fois|a quelle frequence|how many .* per turn|combien .* par tour`),
		[]string{CategoryFrequency, CategoryPlayerCapability},
	},
	{
		regexp.MustCompile(`what can i do on my turn|what can i do during my turn|que puis-je faire a mon tour|que puis je faire a mon tour|que puis-je faire pendant mon tour|que puis je faire pendant mon tour|que peut-on faire a son tour`),
		[]string{CategoryTurn, CategoryAction, CategoryPlayerCapability},
	},
	{
		regexp.MustCompile(`que peut(?:[-']?on| on) faire sur (?:le|la|un|une) (?:plateau|carte|tuile)|que puis[- ]je faire sur (?:le|la|un|une) (?:plateau|carte|tuile)`),
		[]string{CategoryAction, CategoryGameElement, CategoryPlayerCapability},
	},
	{
		regexp.MustCompile(`how can i|how do i|comment puis-je|comment puis je|comment faire|de quelle facon`),
		[]string{CategoryAction, CategoryPlayerCapability},
	},
	{
		regexp.MustCompile(`\b(money|coins?|argent|monnaie|pieces?|payer|cout|prix|buy|sell|acheter|vendre)\b`),
		[]string{CategoryMoney},
	},
	{
		regexp.MustCompile(`\b(points?|score|scoring|marquer|victoire|victory)\b`),
		[]string{CategoryScoring},
	},
	{
		regexp.MustCompile(`\b(can|may|allowed|peux|peut|pouvez|autorise|capacite)\b`),
		[]string{CategoryPlayerCapability},
	},
	{
		regexp.MustCompile(`\b(effect|effet|effects|effets)\b`),
		[]string{CategoryEffect, CategoryGameElement},
	},
}

// DetectCategories assigns overlapping board-game topics to a rule section.
func DetectCategories(title, text string) []string {
	normalized := strings.ToLower(normalize(title + " " + text))
	var categories []string
	for _, rule := range sectionCategoryRules {
		if rule.pattern.MatchString(normalized) {
			categories = append(categories, rule.category)
		}
	}
	if len(categories) == 0 {
		return []string{CategoryGeneral}
	}
	return categories
}

// QuestionCategories maps common rule-question forms to section topics.
func QuestionCategories(question string) []string {
	normalized := strings.ToLower(normalize(question))
	seen := map[string]bool{}
	var categories []string
	for _, rule := range questionCategoryRules {
		if !rule.pattern.MatchString(normalized) {
			continue
		}
		for _, category := range rule.categories {
			if !seen[category] {
				categories = append(categories, category)
				seen[category] = true
			}
		}
	}
	return categories
}
