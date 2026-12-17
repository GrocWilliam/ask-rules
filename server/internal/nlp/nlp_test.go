package nlp

import (
	"reflect"
	"slices"
	"testing"
)

func TestDetectSectionType(t *testing.T) {
	tests := []struct {
		title, text string
		want        SectionType
	}{
		{"", "Mise en place : chaque joueur prend 5 cartes et 3 pièces d'or. Placez le plateau.", TypeSetup},
		{"Fin de la partie", "La partie s'arrête quand la pioche est vide ; on compte les points.", TypeEnd},
		{"", "À votre tour, effectuez deux actions parmi les suivantes.", TypeTurn},
		{"", "Décompte final : chaque tuile rapporte 2 points de victoire.", TypeScoring},
		{"Matériel", "1 plateau, 60 cartes, 4 dés", TypeComponent},
		// « dé » dans « début » ou « carte » ne font plus un composant
		{"", "Au début, posez une carte face visible.", TypeGeneral},
	}
	for _, tt := range tests {
		for range 20 { // l'ordre des règles ne dépend plus d'une map
			if got := DetectSectionType(tt.title, tt.text); got != tt.want {
				t.Fatalf("DetectSectionType(%q, %q) = %s, attendu %s", tt.title, tt.text, got, tt.want)
			}
		}
	}
}

func TestDetectMechanics(t *testing.T) {
	tests := []struct {
		text      string
		want, not []Mechanic
	}{
		// mots accentués, majuscules comprises
		{"Lancez le dé. Une ENCHÈRE commence. Jeu coopératif. Élimination du joueur.",
			[]Mechanic{MechDiceRolling, MechAuction, MechCoopPlay, MechElimination}, nil},
		// sous-chaînes : « or » dans « pour », « main » dans « maintenant », « dé » dans « décidez »
		{"Au début de votre tour, décidez pour maintenant ; mise en place terminée.",
			nil, []Mechanic{MechResourceManage, MechHandMgmt, MechDiceRolling, MechAuction}},
		{"Défaussez une carte de votre main.", []Mechanic{MechHandMgmt}, nil},
	}
	for _, tt := range tests {
		got := DetectMechanics(tt.text)
		for _, m := range tt.want {
			if !slices.Contains(got, m) {
				t.Errorf("DetectMechanics(%q) = %v, manque %s", tt.text, got, m)
			}
		}
		for _, m := range tt.not {
			if slices.Contains(got, m) {
				t.Errorf("DetectMechanics(%q) = %v, %s en trop", tt.text, got, m)
			}
		}
	}
}

func TestExtractGameMeta(t *testing.T) {
	tests := []struct {
		text string
		want map[string]interface{}
	}{
		{"Pour 2 à 5 joueurs, 45 minutes. Âge : 10 ans.",
			map[string]interface{}{"players_min": 2, "players_max": 5, "duration_min": 45, "duration_max": 45, "age_min": 10}},
		{"2-12 joueurs — 30 à 60 min — dès 8 ans",
			map[string]interface{}{"players_min": 2, "players_max": 12, "duration_min": 30, "duration_max": 60, "age_min": 8}},
		// variante « partie à 3 joueurs » et « 4 minerais » ne sont pas des métadonnées
		{"Dans une partie à 3 joueurs, chaque joueur prend 4 minerais.", map[string]interface{}{}},
		{"Une partie à 3 joueurs. Jeu pour 4 joueurs.", map[string]interface{}{"players_min": 4, "players_max": 4}},
	}
	for _, tt := range tests {
		if got := ExtractGameMeta([]string{tt.text}); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("ExtractGameMeta(%q) = %v, attendu %v", tt.text, got, tt.want)
		}
	}
}
