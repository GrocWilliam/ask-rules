// index/pdf.go — PDF → Markdown à partir de la mise en page (pdftotext -bbox-layout)
package index

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"os/exec"
	"sort"
	"strings"
	"unicode/utf8"
)

// extractPDF convertit un PDF en pages Markdown. Les titres viennent de la
// taille de police (hauteur de ligne) et non plus du texte seul : un bloc plus
// grand que le corps de texte devient « # », « ## » ou « ### ».
func extractPDF(absPath string) ([]pageInfo, error) {
	// Ordre de lecture de Poppler (pas -layout, qui entrelace les colonnes)
	out, err := exec.Command("pdftotext", "-enc", "UTF-8", "-bbox-layout", absPath, "-").Output()
	if err != nil {
		return nil, fmt.Errorf("pdftotext: %w (vérifiez que poppler-utils est installé)", err)
	}
	bp, err := parseBBox(out)
	if err != nil {
		return nil, fmt.Errorf("pdftotext -bbox-layout : %w", err)
	}
	pages := bboxToMarkdown(bp)
	return ocrMissingPages(absPath, len(bp), pages), nil
}

// ocrMissingPages passe à l'OCR les pages sans couche texte (PDF scanné, page
// en image). Au mieux : sans tesseract, ces pages restent simplement absentes.
func ocrMissingPages(absPath string, total int, pages []pageInfo) []pageInfo {
	if _, err := exec.LookPath("tesseract"); err != nil {
		return pages
	}
	has := make(map[int]bool, len(pages))
	for _, p := range pages {
		has[p.Number] = true
	}
	var result []pageInfo
	next := 0
	for n := 1; n <= total; n++ {
		if has[n] {
			result = append(result, pages[next])
			next++
			continue
		}
		if t := ocrPage(absPath, n); letterCount(t) >= 20 {
			result = append(result, pageInfo{Number: n, Text: t})
		}
	}
	return result
}

func ocrPage(absPath string, n int) string {
	page := fmt.Sprint(n)
	img, err := exec.Command("pdftoppm", "-f", page, "-l", page, "-r", "300", "-gray", "-png", absPath).Output()
	if err != nil {
		return ""
	}
	cmd := exec.Command("tesseract", "stdin", "stdout", "-l", ocrLang())
	cmd.Stdin = bytes.NewReader(img)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return cleanPageText(ligatures.Replace(string(out)))
}

// ocrLang : français si le modèle est installé (tesseract-ocr-fra), sinon le défaut.
func ocrLang() string {
	out, _ := exec.Command("tesseract", "--list-langs").CombinedOutput()
	for _, l := range strings.Fields(string(out)) {
		if l == "fra" {
			return "fra"
		}
	}
	return "eng"
}

type bboxWord struct {
	XMin float64 `xml:"xMin,attr"`
	XMax float64 `xml:"xMax,attr"`
	Text string  `xml:",chardata"`
}

type bboxLine struct {
	YMin  float64    `xml:"yMin,attr"`
	YMax  float64    `xml:"yMax,attr"`
	Words []bboxWord `xml:"word"`
}

type bboxBlock struct {
	XMin  float64    `xml:"xMin,attr"`
	YMin  float64    `xml:"yMin,attr"`
	XMax  float64    `xml:"xMax,attr"`
	YMax  float64    `xml:"yMax,attr"`
	Lines []bboxLine `xml:"line"`
}

type bboxPage struct {
	Flows []struct {
		Blocks []bboxBlock `xml:"block"`
	} `xml:"flow"`
	Blocks []bboxBlock `xml:"-"` // blocs dans l'ordre de lecture (readingOrder)
}

func parseBBox(data []byte) ([]bboxPage, error) {
	var doc struct {
		Pages []bboxPage `xml:"body>doc>page"`
	}
	// Poppler recopie tels quels les caractères de contrôle du PDF, interdits en XML
	data = bytes.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\r' && r != '\t' {
			return -1
		}
		return r
	}, data)
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	if err := d.Decode(&doc); err != nil {
		return nil, err
	}
	for i := range doc.Pages {
		var all []bboxBlock
		for _, f := range doc.Pages[i].Flows {
			all = append(all, f.Blocks...)
		}
		doc.Pages[i].Blocks = readingOrder(all)
		doc.Pages[i].Flows = nil
	}
	return doc.Pages, nil
}

var ligatures = strings.NewReplacer("ﬁ", "fi", "ﬂ", "fl", "ﬀ", "ff", "ﬃ", "ffi", "ﬄ", "ffl", "ﬅ", "st", "ﬆ", "st", "­", "")

// text recolle les mots d'une ligne. Les titres à lettres espacées sont coupés
// par Poppler (« MATÉRI EL D ES ») : si les écarts de la ligne sont bimodaux,
// les petits écarts sont internes aux mots.
func (l bboxLine) text() string {
	minG, maxG := math.MaxFloat64, 0.0
	for i := 1; i < len(l.Words); i++ {
		g := l.Words[i].XMin - l.Words[i-1].XMax
		minG, maxG = math.Min(minG, g), math.Max(maxG, g)
	}
	// Une espace vaut ~0,2 hauteur de ligne : un écart < 0,12 est interne au mot
	cut := -math.MaxFloat64
	if maxG < 0.12*l.size() {
		cut = math.MaxFloat64
	} else if minG < 0.12*l.size() && maxG > 3*minG {
		cut = (minG + maxG) / 2
	}
	var sb strings.Builder
	for i, w := range l.Words {
		if i > 0 && w.XMin-l.Words[i-1].XMax >= cut {
			sb.WriteByte(' ')
		}
		sb.WriteString(w.Text)
	}
	return ligatures.Replace(sb.String())
}
func (l bboxLine) size() float64 { return l.YMax - l.YMin }
func sizeKey(h float64) int      { return int(math.Round(h)) }
func (b bboxBlock) lines() []string {
	out := make([]string, 0, len(b.Lines))
	for _, l := range b.Lines {
		if t := strings.TrimSpace(l.text()); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// bboxToMarkdown : un bloc Poppler = un paragraphe ; un bloc court dont toutes
// les lignes dépassent de 15 % la taille du corps de texte = un titre.
func bboxToMarkdown(pages []bboxPage) []pageInfo {
	// Taille du corps : la hauteur de ligne qui porte le plus de caractères
	weight := map[int]int{}
	for _, pg := range pages {
		for _, b := range pg.Blocks {
			for _, l := range b.Lines {
				weight[sizeKey(l.size())] += utf8.RuneCountInString(l.text())
			}
		}
	}
	body := 0
	for k, w := range weight {
		if w > weight[body] || (w == weight[body] && k < body) {
			body = k
		}
	}

	headingSize := func(b bboxBlock) int {
		if len(b.Lines) == 0 || len(b.Lines) > 3 {
			return 0
		}
		minH := math.MaxFloat64
		for _, l := range b.Lines {
			minH = math.Min(minH, l.size())
		}
		text := strings.Join(b.lines(), " ")
		if body == 0 || minH < float64(body)*1.15 || utf8.RuneCountInString(text) > 90 || isListMarker(text) ||
			letterCount(text) < 3 || strings.ContainsRune(".,;!?", lastNonSpace(text)) && !isUpperText(text) {
			return 0
		}
		return sizeKey(minH)
	}

	// Niveaux : les tailles de titre répétées, de la plus grande à la plus
	// petite, donnent #, ## et ### ; une taille isolée (couverture, accroche)
	// prend le niveau de la taille répétée juste au-dessus.
	count := map[int]int{}
	for _, pg := range pages {
		for _, b := range pg.Blocks {
			if s := headingSize(b); s > 0 {
				count[s]++
			}
		}
	}
	var repeated []int
	for s, n := range count {
		if n >= 2 {
			repeated = append(repeated, s)
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(repeated)))
	level := func(s int) int {
		for i := len(repeated) - 1; i >= 0; i-- {
			if s <= repeated[i] {
				return min(i+1, 3)
			}
		}
		return 1
	}

	// Trop peu de titres par la taille : ce livret les distingue autrement
	// (gras, majuscules). Pas de « # » : le chunker reprend alors l'heuristique
	// sur le texte (isHeading).
	headings := 0
	for _, n := range count {
		headings += n
	}
	useSize := headings > len(pages)/2

	var result []pageInfo
	for i, pg := range pages {
		var md strings.Builder
		for _, b := range pg.Blocks {
			lines := b.lines()
			if len(lines) == 0 {
				continue
			}
			if s := headingSize(b); s > 0 && useSize {
				md.WriteString(strings.Repeat("#", level(s)) + " " + unspace(strings.Join(lines, " ")))
			} else {
				md.WriteString(strings.Join(lines, "\n"))
			}
			md.WriteString("\n\n")
		}
		if t := cleanPageText(md.String()); t != "" {
			result = append(result, pageInfo{Number: i + 1, Text: t})
		}
	}
	return result
}

// unspace recolle un titre espacé lettre à lettre : « H I S T O R I Q U E » → « HISTORIQUE ».
func unspace(s string) string {
	words := strings.Fields(s)
	for _, w := range words {
		if utf8.RuneCountInString(w) != 1 {
			return s
		}
	}
	if len(words) < 3 {
		return s
	}
	return strings.Join(words, "")
}

// markdownHeading lit un titre Markdown « ## Titre » : niveau et texte, ou 0.
func markdownHeading(line string) (int, string) {
	n := 0
	for n < len(line) && line[n] == '#' {
		n++
	}
	if n == 0 || n > 6 || n >= len(line) || line[n] != ' ' {
		return 0, line
	}
	return n, strings.TrimSpace(line[n:])
}

// gutter : écart horizontal minimal (pt) entre deux colonnes de texte.
const gutter = 5

// readingOrder remet les blocs d'une page dans l'ordre de lecture : colonnes
// de gauche à droite, chacune de haut en bas. Poppler range les blocs par
// hauteur et alterne entre colonnes. Coupe XY récursive : on coupe d'abord aux
// gouttières verticales ; un bloc pleine largeur (titre, bandeau) en empêche,
// on coupe alors en bandes horizontales, puis chaque bande en colonnes.
func readingOrder(blocks []bboxBlock) []bboxBlock {
	if len(blocks) <= 1 {
		return blocks
	}
	if cols := splitAxis(blocks, true); len(cols) > 1 {
		var out []bboxBlock
		for _, c := range cols {
			out = append(out, readingOrder(c)...)
		}
		return out
	}
	bands := splitAxis(blocks, false)
	if len(bands) == 1 {
		return blocks // ni gouttière ni bande : ordre de Poppler
	}
	// Recoller les bandes voisines tant qu'elles gardent la même gouttière :
	// sinon deux colonnes aux paragraphes alignés seraient lues ligne à ligne.
	var merged [][]bboxBlock
	for _, b := range bands {
		if n := len(merged); n > 0 {
			joined := append(append([]bboxBlock{}, merged[n-1]...), b...)
			if len(splitAxis(joined, true)) > 1 {
				merged[n-1] = joined
				continue
			}
		}
		merged = append(merged, b)
	}
	if len(merged) == 1 {
		return blocks
	}
	var out []bboxBlock
	for _, b := range merged {
		out = append(out, readingOrder(b)...)
	}
	return out
}

// splitAxis groupe les blocs séparés par un vide : en x (colonnes, écart ≥
// gutter) ou en y (bandes). Les groupes sont rendus de gauche à droite ou de
// haut en bas ; dans un groupe, l'ordre de Poppler est conservé.
func splitAxis(blocks []bboxBlock, vertical bool) [][]bboxBlock {
	span := func(b bboxBlock) (float64, float64) {
		if vertical {
			return b.XMin, b.XMax
		}
		return b.YMin, b.YMax
	}
	minGap := 0.0
	if vertical {
		minGap = gutter
	}
	idx := make([]int, len(blocks))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		la, _ := span(blocks[idx[a]])
		lb, _ := span(blocks[idx[b]])
		return la < lb
	})
	group := make([]int, len(blocks))
	g, end := 0, math.Inf(-1)
	for n, i := range idx {
		lo, hi := span(blocks[i])
		if n > 0 && lo >= end+minGap {
			g++
		}
		group[i] = g
		// Les étiquettes (une ligne étroite : lieu sur une carte, légende) ne
		// ferment pas une gouttière
		if b := blocks[i]; n == 0 || len(b.Lines) > 1 || b.XMax-b.XMin >= 60 {
			end = math.Max(end, hi)
		}
	}
	out := make([][]bboxBlock, g+1)
	for i, b := range blocks {
		out[group[i]] = append(out[group[i]], b)
	}
	return out
}
