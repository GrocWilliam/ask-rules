package index

import (
	"fmt"
	"strings"
	"testing"
)

func TestChunkPages_TracksPages(t *testing.T) {
	para := func(topic string) string {
		return strings.Repeat("Les joueurs doivent placer leurs jetons "+topic+" sur le plateau principal. ", 6)
	}
	pages := []pageInfo{
		{Number: 1, Text: para("rouges")},
		{Number: 2, Text: para("bleus")},
		{Number: 4, Text: para("verts") + "\n\n" + para("jaunes")},
	}

	chunks := chunkPages(pages)
	if len(chunks) == 0 {
		t.Fatal("aucun chunk")
	}
	for _, c := range chunks {
		for _, pg := range pages {
			if strings.Contains(c.Text, strings.TrimSpace(pg.Text)[:60]) && (pg.Number < c.PageStart || pg.Number > c.PageEnd) {
				t.Errorf("chunk p.%d-%d contient le texte de la page %d", c.PageStart, c.PageEnd, pg.Number)
			}
		}
	}
	last := chunks[len(chunks)-1]
	if last.PageEnd != 4 {
		t.Errorf("dernier chunk : page de fin %d, attendu 4", last.PageEnd)
	}
}

func TestChunkPages_ContinuationAcrossPages(t *testing.T) {
	// Une phrase coupée par un saut de page doit être recollée et couvrir les deux pages
	pages := []pageInfo{
		{Number: 3, Text: strings.Repeat("Chaque joueur reçoit des ressources au début du tour. ", 4) + "À la fin de la manche, chaque joueur"},
		{Number: 4, Text: "défausse les cartes restantes de sa main et pioche cinq nouvelles cartes pour la manche suivante."},
	}

	chunks := chunkPages(pages)
	if len(chunks) != 1 {
		t.Fatalf("attendu 1 chunk, obtenu %d", len(chunks))
	}
	if chunks[0].PageStart != 3 || chunks[0].PageEnd != 4 {
		t.Errorf("chunk p.%d-%d, attendu p.3-4", chunks[0].PageStart, chunks[0].PageEnd)
	}
}

func TestChunkPages_HeadingsSplitChapters(t *testing.T) {
	rule := strings.Repeat("Le joueur actif pioche deux cartes et les ajoute à sa main. ", 4)
	pages := []pageInfo{
		{Number: 2, Text: "MODE SOLO\n\nCombat\n" + rule},
		{Number: 5, Text: "MODE MULTIJOUEUR\nCombat\n" + rule},
	}

	chunks := chunkPages(pages)
	if len(chunks) != 2 {
		t.Fatalf("attendu 1 chunk par chapitre, obtenu %d : %+v", len(chunks), chunks)
	}
	if chunks[0].Heading != "MODE SOLO > Combat" || chunks[1].Heading != "MODE MULTIJOUEUR > Combat" {
		t.Errorf("chapitres : %q / %q", chunks[0].Heading, chunks[1].Heading)
	}
	if !strings.HasPrefix(chunks[1].Text, "MODE MULTIJOUEUR") {
		t.Errorf("le titre doit rester dans le texte du chunk : %q", chunks[1].Text[:40])
	}
}

func TestIsHeading(t *testing.T) {
	cases := []struct {
		line, prev, next string
		want             bool
	}{
		{"TOUR DE JEU", "Fin de la mise en place.", "Chaque tour comporte 5 phases.", true},
		{"Mise en place", "", "Chaque joueur prend un plateau.", true},
		{"2. PHASE D'ACTION", "", "Le joueur actif…", true},
		// Ligne de colonne étroite : la phrase continue
		{"Le joueur actif pioche", "", "deux cartes.", false},
		{"Le joueur actif pioche", "Il commence.", "Deux cartes.", false}, // casse normale hors début de bloc
		{"MISSION", "au maximum 3 cartes", "en main.", false},
		{"Fin de partie.", "", "Le joueur…", false},
		{"1. Piocher deux cartes", "", "Puis jouer.", false}, // élément de liste
		// Relevés sur Les Châteaux de Bourgogne
		{"Monastères (jaunes) : voir pages 9 à 11", "", "Navires (bleu)", false},
		{"4 joueurs : 2 boucliers par dépôt", "", "", false},
		{"H 55h", "", "Animal (vert clair)", false},
		{"Les tuiles Monastère", "", "Le jeu base inclut 26 tuiles.", true},
	}
	for _, c := range cases {
		if got := isHeading(c.line, c.prev, c.next); got != c.want {
			t.Errorf("isHeading(%q, %q, %q) = %v, attendu %v", c.line, c.prev, c.next, got, c.want)
		}
	}
}

func TestBBoxToMarkdown_HeadingsFromFontSize(t *testing.T) {
	// Mots positionnés : espace normale de 0,25 hauteur de ligne
	line := func(h float64, text string) string {
		var words string
		x := 0.0
		for _, w := range strings.Fields(text) {
			end := x + float64(len([]rune(w)))*h*0.5
			words += fmt.Sprintf(`<word xMin="%g" xMax="%g">%s</word>`, x, end, w)
			x = end + h*0.25
		}
		return fmt.Sprintf(`<line yMin="0" yMax="%g">%s</line>`, h, words)
	}
	block := func(lines ...string) string { return "<block>" + strings.Join(lines, "") + "</block>" }
	body := strings.Repeat("Chaque joueur pioche une carte puis la pose devant lui. ", 3)
	page := func(blocks ...string) string { return "<page><flow>" + strings.Join(blocks, "") + "</flow></page>" }
	xmlDoc := `<!DOCTYPE html><html><body><doc>` +
		page(block(line(25, "[D] Le plateau")), block(line(19, "D.1. Territoires")),
			block(line(13, body), line(13, "• Placer un jeton")),
			block(line(13, "Petite note en corps normal"))) +
		page(block(line(25, "H I S T O R I Q U E")), block(line(19, "D.2. Les ﬁles")), block(line(13, body))) +
		`</doc></body></html>`

	bp, err := parseBBox([]byte(xmlDoc))
	if err != nil {
		t.Fatal(err)
	}
	pages := bboxToMarkdown(bp)
	if len(pages) != 2 || pages[1].Number != 2 {
		t.Fatalf("pages : %+v", pages)
	}
	for _, want := range []string{"# [D] Le plateau", "## D.1. Territoires", "\n• Placer un jeton"} {
		if !strings.Contains(pages[0].Text, want) {
			t.Errorf("%q absent de %q", want, pages[0].Text)
		}
	}
	if strings.Contains(pages[0].Text, "# Petite note") {
		t.Errorf("texte de taille normale pris pour un titre : %q", pages[0].Text)
	}
	if !strings.Contains(pages[1].Text, "# HISTORIQUE") || !strings.Contains(pages[1].Text, "## D.2. Les files") {
		t.Errorf("titre espacé ou ligature non corrigé : %q", pages[1].Text)
	}

	// Titre à lettres espacées coupé par Poppler : écarts de 0,09 dans les mots, 0,4 entre eux
	tracked := bboxLine{YMin: 0, YMax: 10, Words: []bboxWord{
		{0, 30, "MATÉRI"}, {30.9, 40, "EL"}, {44, 50, "D"}, {50.9, 60, "ES"}, {64, 100, "JOUEURS"}}}
	if got := tracked.text(); got != "MATÉRIEL DES JOUEURS" {
		t.Errorf("mots espacés : %q", got)
	}
	// Texte serré dans une ligne haute (Gunsen, p. 11) : écarts de 1,44-1,71 pour
	// une hauteur de 14,4, ce sont de vraies espaces
	tight := bboxLine{YMin: 0, YMax: 14.43, Words: []bboxWord{
		{0, 3.8, "À"}, {5.35, 25.7, "votre"}, {27.41, 46.2, "tour,"}, {47.64, 86.07, "choisissez"}}}
	if got := tight.text(); got != "À votre tour, choisissez" {
		t.Errorf("texte serré : %q", got)
	}
	// Mots coupés en morceaux sans écart, sur une ligne qui couvre deux colonnes
	// (L'Auberge Sanglante, p. 7) : le grand écart entre colonnes ne doit pas
	// faire prendre les espaces pour des écarts internes
	split := bboxLine{YMin: 0, YMax: 10.8, Words: []bboxWord{
		{0, 7, "par"}, {9.1, 12, "d"}, {12, 15, "é"}, {15, 25, "pen"}, {27.1, 37, "que"}, {45, 55, "vous"}, {58.99, 75, "avez"}}}
	if got := split.text(); got != "par dépen que vous avez" {
		t.Errorf("mots coupés : %q", got)
	}

	chunks := chunkPages(pages)
	last := chunks[len(chunks)-1]
	if last.Heading != "HISTORIQUE > D.2. Les files" {
		t.Errorf("chemin de titres : %q", last.Heading)
	}
	if chunks[0].Heading != "[D] Le plateau > D.1. Territoires" {
		t.Errorf("chemin de titres : %q", chunks[0].Heading)
	}
}

func TestReadingOrder_Columns(t *testing.T) {
	blk := func(x0, y0, x1, y1 float64, text string) bboxBlock {
		return bboxBlock{XMin: x0, YMin: y0, XMax: x1, YMax: y1, Lines: []bboxLine{{YMax: 10, Words: []bboxWord{{XMax: 1, Text: text}}}, {}}}
	}
	label := blk(290, 120, 320, 130, "TURQUIE") // étiquette de carte dans la gouttière
	label.Lines = label.Lines[:1]
	// Ordre de Poppler : par hauteur, en alternant les colonnes
	blocks := []bboxBlock{
		blk(30, 10, 560, 30, "TITRE"),
		blk(310, 40, 560, 80, "D1"), blk(30, 40, 280, 80, "G1"),
		label,
		blk(310, 90, 560, 200, "D2"), blk(30, 90, 280, 200, "G2"),
		blk(30, 210, 560, 230, "BANDEAU"),
		blk(310, 240, 560, 300, "D3"), blk(30, 240, 280, 300, "G3"),
	}
	var got []string
	for _, b := range readingOrder(blocks) {
		got = append(got, b.Lines[0].Words[0].Text)
	}
	if want := "TITRE G1 G2 TURQUIE D1 D2 BANDEAU G3 D3"; strings.Join(got, " ") != want {
		t.Errorf("ordre : %v, attendu %s", got, want)
	}

	// Titres en marge gauche, texte à droite : lecture ligne à ligne
	side := func(y float64, text string) bboxBlock {
		b := blk(10, y, 90, y+10, text)
		b.Lines = b.Lines[:1]
		return b
	}
	blocks = []bboxBlock{side(0, "Carte"), side(100, "Figurine"), blk(120, 0, 500, 80, "T1"), blk(120, 100, 500, 180, "T2")}
	got = nil
	for _, b := range readingOrder(blocks) {
		got = append(got, b.Lines[0].Words[0].Text)
	}
	if want := "Carte T1 Figurine T2"; strings.Join(got, " ") != want {
		t.Errorf("titres en marge : %v, attendu %s", got, want)
	}
}

func TestParseHOCR(t *testing.T) {
	word := func(x0, x1, conf int, w string) string {
		return fmt.Sprintf(`<span class='ocrx_word' title='bbox %d 0 %d 20; x_wconf %d'>%s</span>`, x0, x1, conf, w)
	}
	line := func(size int, words ...string) string {
		return fmt.Sprintf(`<span class='ocr_line' title="bbox 0 0 500 30; x_size %d">%s</span>`, size, strings.Join(words, " "))
	}
	par := func(y int, lines ...string) string {
		return fmt.Sprintf(`<p class='ocr_par' title="bbox 100 %d 600 %d">%s</p>`, y, y+50, strings.Join(lines, ""))
	}
	doc := `<html><body><div class='ocr_page'>` +
		par(0, line(34, word(0, 80, 96, "Figurine"))) +
		par(60, line(23, word(0, 10, 0, "h"), word(20, 90, 93, "joueur"), word(100, 160, 0, "d&#39;inventaire")),
			line(23, word(0, 40, 90, "#"), word(50, 90, 96, "fin."))) +
		`</div></body></html>`
	p := parseHOCR([]byte(doc))
	if len(p.Blocks) != 2 || p.Blocks[0].Lines[0].size() != 34 {
		t.Fatalf("blocs : %+v", p.Blocks)
	}
	if got := strings.Join(p.Blocks[1].lines(), " / "); got != "joueur d'inventaire / fin." {
		t.Errorf("mots : %q", got)
	}
}

func TestCleanPageText_HyphenAcrossBlankLine(t *testing.T) {
	if got := cleanPageText("vous pouvez commen-\n\ncer à explorer"); got != "vous pouvez commencer à explorer" {
		t.Errorf("césure : %q", got)
	}
	if got := cleanPageText("Phase A-\n\nB"); !strings.Contains(got, "A-") {
		t.Errorf("tiret gardé avant une majuscule : %q", got)
	}
}
