package nlp

import (
	"reflect"
	"testing"
)

func TestDetectCategories(t *testing.T) {
	got := DetectCategories("Votre tour", "Vous pouvez choisir une action. Payez 2 pièces pour gagner 3 points. Une fois par tour, vous pouvez activer l'effet de la carte.")
	want := []string{
		CategoryTurn,
		CategoryAction,
		CategoryGameElement,
		CategoryPlayerCapability,
		CategoryScoring,
		CategoryMoney,
		CategoryEffect,
		CategoryFrequency,
	}
	for _, category := range want {
		if !containsCategory(got, category) {
			t.Errorf("DetectCategories() = %v, catégorie manquante %q", got, category)
		}
	}
}

func TestDetectCategoriesFallsBackToGeneral(t *testing.T) {
	got := DetectCategories("Introduction", "This section contains no matching rule topic.")
	if len(got) != 1 || got[0] != CategoryGeneral {
		t.Fatalf("DetectCategories() = %v, want [%s]", got, CategoryGeneral)
	}
}

func TestDetectCategoriesSetupAndWinCondition(t *testing.T) {
	got := DetectCategories("Mise en place", "Le joueur qui atteint 10 points remporte la partie.")
	for _, category := range []string{CategorySetup, CategoryScoring, CategoryWinCondition} {
		if !containsCategory(got, category) {
			t.Errorf("DetectCategories() = %v, catégorie manquante %q", got, category)
		}
	}
}

func TestQuestionCategories(t *testing.T) {
	tests := []struct {
		question string
		want     []string
	}{
		{"How to play?", []string{CategorySetup, CategoryTurn, CategoryAction}},
		{"What is the effect of this card?", []string{CategoryGameElement, CategoryEffect}},
		{"How can I do this?", []string{CategoryAction, CategoryPlayerCapability}},
		{"How to win?", []string{CategoryWinCondition, CategoryScoring}},
		{"How many times can I use this per turn?", []string{CategoryFrequency, CategoryPlayerCapability}},
		{"What can I do on my turn?", []string{CategoryTurn, CategoryAction, CategoryPlayerCapability}},
		{"Que peut'on faire sur le plateau Black Angel ?", []string{CategoryAction, CategoryGameElement, CategoryPlayerCapability}},
	}

	for _, test := range tests {
		got := QuestionCategories(test.question)
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("QuestionCategories(%q) = %v, want %v", test.question, got, test.want)
		}
	}
}

func containsCategory(categories []string, want string) bool {
	for _, category := range categories {
		if category == want {
			return true
		}
	}
	return false
}
