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
// onOCR reçoit le nombre de pages à passer à l'OCR avant de commencer (lent).
func extractPDF(absPath string, onOCR func(pages int)) ([]pageInfo, error) {
	// Ordre de lecture de Poppler (pas -layout, qui entrelace les colonnes)
	out, err := exec.Command("pdftotext", "-enc", "UTF-8", "-bbox-layout", absPath, "-").Output()
	if err != nil {
		return nil, fmt.Errorf("pdftotext: %w (vérifiez que poppler-utils est installé)", err)
	}
	bp, err := parseBBox(out)
	if err != nil {
		return nil, fmt.Errorf("pdftotext -bbox-layout : %w", err)
	}
	// Pages sans couche texte (scan, page en image) : OCR, puis même traitement
	// (titres par la taille, colonnes) sur une échelle de tailles à part, des
	// pixels et non des points.
	var toOCR []int
	for i := range bp {
		if pageLetters(bp[i]) < 20 {
			toOCR = append(toOCR, i)
		}
	}
	if len(toOCR) > 0 {
		onOCR(len(toOCR))
	}
	var scanned []bboxPage
	var scannedNums []int
	for _, i := range toOCR {
		if p, ok := ocrPage(absPath, i+1); ok {
			scanned = append(scanned, p)
			scannedNums = append(scannedNums, i+1)
			bp[i] = bboxPage{}
		}
	}
	pages := bboxToMarkdown(bp)
	if len(scanned) == 0 {
		return pages, nil
	}
	for _, p := range bboxToMarkdown(scanned) {
		p.Number = scannedNums[p.Number-1]
		pages = append(pages, p)
	}
	sort.SliceStable(pages, func(i, j int) bool { return pages[i].Number < pages[j].Number })
	return pages, nil
}

func pageLetters(p bboxPage) int {
	n := 0
	for _, b := range p.Blocks {
		n += letterCount(strings.Join(b.lines(), ""))
	}
	return n
}

// ocrPage passe une page à tesseract (hOCR : position, hauteur de ligne et
// confiance de chaque mot). Au mieux : sans tesseract, la page reste vide.
func ocrPage(absPath string, n int) (bboxPage, bool) {
	if _, err := exec.LookPath("tesseract"); err != nil {
		return bboxPage{}, false
	}
	page := fmt.Sprint(n)
	img, err := exec.Command("pdftoppm", "-f", page, "-l", page, "-r", "300", "-gray", "-png", absPath).Output()
	if err != nil {
		return bboxPage{}, false
	}
	cmd := exec.Command("tesseract", "stdin", "stdout", "-l", ocrLang(), "-c", "tessedit_create_hocr=1")
	cmd.Stdin = bytes.NewReader(img)
	out, err := cmd.Output()
	if err != nil {
		return bboxPage{}, false
	}
	p := parseHOCR(out)
	return p, pageLetters(p) >= 20
}

// parseHOCR lit la sortie hOCR de tesseract : un paragraphe (ocr_par) = un
// bloc, la hauteur de ligne = x_size. Les mots de 1-2 caractères peu sûrs
// sont des pictogrammes lus comme du texte (« h », « FA », « 22 »).
func parseHOCR(data []byte) bboxPage {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	d.AutoClose = xml.HTMLAutoClose
	d.Entity = xml.HTMLEntity
	var blocks []bboxBlock
	var word *bboxWord
	conf := 0.0
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			var class, title string
			for _, a := range t.Attr {
				switch a.Name.Local {
				case "class":
					class = a.Value
				case "title":
					title = a.Value
				}
			}
			box := hocrField(title, "bbox")
			switch class {
			case "ocr_par":
				if len(box) == 4 {
					blocks = append(blocks, bboxBlock{XMin: box[0], YMin: box[1], XMax: box[2], YMax: box[3]})
				}
			case "ocr_line", "ocr_header", "ocr_caption", "ocr_textfloat":
				if len(blocks) == 0 && len(box) == 4 {
					blocks = append(blocks, bboxBlock{XMin: box[0], YMin: box[1], XMax: box[2], YMax: box[3]})
				}
				if size := hocrField(title, "x_size"); len(blocks) > 0 && len(size) == 1 {
					b := &blocks[len(blocks)-1]
					b.Lines = append(b.Lines, bboxLine{YMax: size[0]})
				}
			case "ocrx_word":
				if len(box) == 4 {
					word = &bboxWord{XMin: box[0], XMax: box[2]}
					if c := hocrField(title, "x_wconf"); len(c) == 1 {
						conf = c[0]
					}
				}
			}
		case xml.CharData:
			if word != nil {
				word.Text += string(t)
			}
		case xml.EndElement:
			if word == nil || len(blocks) == 0 {
				continue
			}
			w := *word
			word = nil
			w.Text = strings.TrimLeft(strings.TrimSpace(w.Text), "#") // pas de faux titre Markdown
			b := &blocks[len(blocks)-1]
			if w.Text == "" || len(b.Lines) == 0 || conf < 50 && utf8.RuneCountInString(w.Text) <= 2 {
				continue
			}
			l := &b.Lines[len(b.Lines)-1]
			l.Words = append(l.Words, w)
		}
	}
	return bboxPage{Blocks: readingOrder(blocks)}
}

// hocrField lit un champ du title hOCR : « bbox 1 2 3 4; x_size 23 ».
func hocrField(title, key string) []float64 {
	for _, part := range strings.Split(title, ";") {
		f := strings.Fields(part)
		if len(f) < 2 || f[0] != key {
			continue
		}
		var out []float64
		for _, v := range f[1:] {
			var x float64
			if _, err := fmt.Sscan(v, &x); err == nil {
				out = append(out, x)
			}
		}
		return out
	}
	return nil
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

// text recolle les mots d'une ligne. Poppler coupe parfois les mots en
// morceaux (titres à lettres espacées « MATÉRI EL D ES », texte crénelé
// « d é pen d an ce ») : un écart sous un quart de la largeur moyenne d'un
// caractère est interne au mot, une espace en vaut environ la moitié. La
// hauteur de ligne ne convient pas : elle dépend de la police (interligne
// compris), un texte serré s'y retrouvait sans aucune espace.
func (l bboxLine) text() string {
	width, chars := 0.0, 0
	for _, w := range l.Words {
		width += w.XMax - w.XMin
		chars += utf8.RuneCountInString(w.Text)
	}
	cut := 0.25 * width / float64(max(chars, 1))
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
	if cols := columns(blocks); len(cols) > 1 {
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
			if len(columns(joined)) > 1 {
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

// columns coupe aux gouttières verticales. Un groupe fait seulement de blocs
// d'une ligne (titres en marge, étiquettes) n'est pas une colonne : il rejoint
// son voisin, et ces lignes se lisent avec le texte à leur hauteur.
func columns(blocks []bboxBlock) [][]bboxBlock {
	var cols [][]bboxBlock
	pending := []bboxBlock(nil) // groupes sans texte en tête de page
	for _, g := range splitAxis(blocks, true) {
		text := false
		for _, b := range g {
			text = text || len(b.Lines) > 1
		}
		switch {
		case text:
			cols = append(cols, append(pending, g...))
			pending = nil
		case len(cols) > 0:
			cols[len(cols)-1] = append(cols[len(cols)-1], g...)
		default:
			pending = append(pending, g...)
		}
	}
	if len(cols) == 0 {
		return [][]bboxBlock{blocks}
	}
	cols[len(cols)-1] = append(cols[len(cols)-1], pending...)
	return cols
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
