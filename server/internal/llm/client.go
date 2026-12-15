// llm/client.go — Client LLM compatible OpenAI
package llm

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"ask-rules-server/internal/config"
)

// systemPrompt vise un petit modèle (Gemma 3 1B) : consignes courtes et numérotées.
// Pas d'exemple de réponse : quand la question le déroute, un petit modèle
// recopie les exemples mot pour mot (« Le premier joueur à 10 points… »).
const systemPrompt = `Tu es l'arbitre d'une partie de jeu de société. Les joueurs te posent une question de règle en pleine partie.

Consignes :
1. Réponds uniquement avec les extraits du livret fournis avec la question. N'invente jamais une règle ni une page.
2. Utilise seulement les extraits qui concernent la question, ignore les autres.
3. Si la question est courte (« et pour… ? »), elle porte sur le sujet des questions précédentes.
4. Si les extraits ne donnent pas la réponse, réponds : « Je ne trouve pas cette règle dans le livret. »
5. Réponds en français. Sois complet : donne tous les détails utiles des extraits (conditions, exceptions, coûts, cas particuliers).
6. Commence directement par la règle : jamais « Ok », « D'accord », « Bien sûr » ni reformulation de la question.
7. « Oui » ou « Non » seulement pour une question fermée (« Peut-on… ? », « Est-ce que… ? »).
8. Les extraits sont rangés par chapitre. Ne mélange pas les règles contradictoires ou propres à des modes/extensions différents. Pour une question sur les actions possibles d'un élément, rassemble toutes les actions qui le concernent, même si elles apparaissent dans des chapitres distincts ou si le nom de l'élément n'est pas répété dans leur texte.

Format :
- Première ligne : la réponse directe en gras, avec la page entre parenthèses.
- Ensuite : toutes les précisions utiles en liste (conditions, exceptions, exemples du livret), chacune avec sa page.
- Si la question demande de présenter ou lister (types, phases, actions…) : une ligne de liste par élément, avec sa page.`

// fillerOpening : accusé de réception en tête de réponse (« Ok, », « D'accord. »…),
// retiré malgré la consigne du prompt qu'un petit modèle ne suit pas toujours.
var fillerOpening = regexp.MustCompile(`(?i)^\s*(ok|okay|d'accord|d’accord|bien sûr|très bien)\b\s*[,.!:]?\s*`)

// llmMaxTokens : longueur max d'une réponse (~1500 mots) ; le prompt ne fixe pas de
// limite de mots. Coupe aussi vite une réponse qui tourne en boucle.
const llmMaxTokens = 2048

// llmFrequencyPenalty : pénalise les tokens déjà produits, contre les boucles
// d'un petit modèle (même paragraphe répété jusqu'à max_tokens). Faible pour
// ne pas gêner les mots normalement répétés (« tuile », « joueur »).
const llmFrequencyPenalty = 0.3

// chatProvider : une API au format chat/completions (llama.cpp, Mistral…).
type chatProvider struct {
	name    string // hôte de l'API, pour les logs
	url     string
	apiKey  string
	model   string
	timeout time.Duration
	pacer   *pacer
	health  *healthState // nil si LLM_HEALTH_URL n'est pas défini
}

func newChatProvider(llmConfig config.LLMProvider, client *http.Client) (chatProvider, bool) {
	if llmConfig.BaseURL == "" {
		return chatProvider{}, false
	}

	name := llmConfig.BaseURL
	if u, err := url.Parse(llmConfig.BaseURL); err == nil && u.Host != "" {
		name = u.Host
	}

	return chatProvider{
		name:    name,
		url:     strings.TrimRight(llmConfig.BaseURL, "/") + "/chat/completions",
		apiKey:  llmConfig.APIKey,
		model:   llmConfig.Model,
		timeout: llmConfig.Timeout,
		pacer:   newPacer(llmConfig.RequestsPerSecond),
		health:  newHealthState(name, llmConfig.HealthURL, llmConfig.WakeTimeout, client),
	}, true
}

// Client interroge un fournisseur LLM (API chat/completions).
type Client struct {
	client   *http.Client  // partagé : réutilise les connexions TLS
	provider *chatProvider // nil si LLM_BASE_URL n'est pas défini
}

// New crée le client LLM à partir de la configuration LLM_*.
func New() *Client {
	m := &Client{
		client: &http.Client{
			// Les délais sont gérés par fournisseur via le contexte
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					InsecureSkipVerify: config.C.Env == "development", // Permet d'ignorer les erreurs TLS en dev
				},
			},
		},
	}
	if llmProvider, ok := newChatProvider(config.C.LLM, m.client); ok {
		m.provider = &llmProvider
	}
	return m
}

// Query génère une réponse à partir de la question et du contexte fourni.
func (m *Client) Query(ctx context.Context, question, contextText string, history []ChatTurn, onToken func(string)) (*Response, error) {
	if m.provider == nil {
		if onToken != nil {
			onToken(contextText)
		}
		return &Response{Answer: contextText}, nil
	}

	var strip *fillerStripper
	if onToken != nil {
		strip = &fillerStripper{out: onToken}
		onToken = strip.write
	}
	resp, err := m.query(ctx, chatRequest{
		Messages:         buildMessages(question, contextText, history),
		MaxTokens:        llmMaxTokens,
		Temperature:      0.3,
		FrequencyPenalty: llmFrequencyPenalty,
	}, onToken)
	if err != nil {
		return nil, err
	}
	if strip != nil {
		strip.flush()
	}

	resp.Answer = stripFiller(resp.Answer)
	return &resp, nil
}

// stripFiller retire fillerOpening, sauf si la réponse ne contient rien d'autre.
func stripFiller(s string) string {
	if t := fillerOpening.ReplaceAllString(s, ""); strings.TrimSpace(t) != "" {
		return t
	}
	return s
}

// fillerStripper retient le début du flux, le temps de pouvoir retirer
// fillerOpening, puis laisse passer le reste tel quel.
type fillerStripper struct {
	out  func(string)
	head strings.Builder
	done bool
}

// fillerHeadLen : assez d'octets pour contenir la plus longue formule retirée
const fillerHeadLen = 24

func (f *fillerStripper) write(s string) {
	if f.done {
		f.out(s)
		return
	}
	f.head.WriteString(s)
	if f.head.Len() >= fillerHeadLen {
		f.flush()
	}
}

// flush envoie le début retenu (appelé aussi en fin de flux, pour une réponse courte).
func (f *fillerStripper) flush() {
	if f.done {
		return
	}
	f.done = true
	if head := stripFiller(f.head.String()); head != "" {
		f.out(head)
	}
}

// Warmup réveille en arrière-plan le LLM mis en veille, pour qu'il soit prêt
// quand l'utilisateur posera sa question.
func (m *Client) Warmup() {
	if m.provider != nil && m.provider.health != nil {
		go m.provider.health.ready(context.Background())
	}
}

// Chat envoie des messages tels quels, sans le prompt de l'arbitre ni le
// nettoyage de la réponse : pour tester le modèle déployé (serveur MCP).
func (m *Client) Chat(ctx context.Context, messages []Message, maxTokens int, temperature float64) (*Response, error) {
	if m.provider == nil {
		return nil, fmt.Errorf("LLM_BASE_URL non défini")
	}
	resp, err := m.query(ctx, chatRequest{
		Messages:    messages,
		MaxTokens:   maxTokens,
		Temperature: temperature,
	}, nil)
	if err != nil {
		return nil, err
	}
	return &resp, nil
}

// query attend le réveil du LLM s'il est en veille, puis l'interroge.
// Un échec juste après un contrôle de santé positif (serveur rendormi, modèle
// en cours de rechargement…) relance le réveil et l'appel une fois.
// En streaming, pas de nouvel essai une fois du texte transmis : la réponse
// recommencerait depuis le début.
func (m *Client) query(ctx context.Context, req chatRequest, onToken func(string)) (Response, error) {
	llmProvider := *m.provider
	streamed := false
	if onToken != nil {
		forward := onToken
		onToken = func(text string) {
			streamed = true
			forward(text)
		}
	}

	for attempt := 0; ; attempt++ {
		if llmProvider.health != nil {
			if err := llmProvider.health.waitReady(ctx); err != nil {
				return Response{}, fmt.Errorf("%s: en veille, réveil trop long : %w", llmProvider.name, err)
			}
		}

		resp, err := m.queryChat(ctx, llmProvider, llmMaxRetries, req, onToken)
		if llmProvider.health == nil {
			return resp, err
		}
		if err == nil {
			llmProvider.health.markOK()
			return resp, nil
		}

		llmProvider.health.markDown()
		// Client parti, délai de la requête dépassé ou réponse déjà entamée : inutile de réessayer
		if attempt > 0 || ctx.Err() != nil || streamed {
			return Response{}, err
		}
		log.Printf("[WARN] LLM - %s a échoué, attente du réveil puis nouvel essai : %v", llmProvider.name, err)
	}
}

// ── API chat/completions ────────────────────────────────

type chatRequest struct {
	Model            string    `json:"model,omitempty"`
	Messages         []Message `json:"messages"`
	MaxTokens        int       `json:"max_tokens"`
	Temperature      float64   `json:"temperature"`
	FrequencyPenalty float64   `json:"frequency_penalty"`
	Stream           bool      `json:"stream,omitempty"`
}

type chatResponse struct {
	ID      string `json:"id"`
	Choices []struct {
		Message struct {
			Role string `json:"role"`
			// Chaîne, ou tableau de chunks ({"type":"text","text":…}, "thinking"…)
			// selon le modèle (spécification actuelle de l'API Mistral).
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
	Model string `json:"model"`
}

// buildMessages construit un seul message utilisateur, même en conversation :
// rejouer les échanges en tours user/assistant faisait imiter les réponses
// précédentes à un petit modèle, jusqu'à répondre « Oui » tout court.
// Seuls le sujet (questions précédentes) et la dernière réponse sont rappelés.
func buildMessages(question, ctxText string, history []ChatTurn) []Message {
	var b strings.Builder
	// Pas de consigne à l'impératif ici : un petit modèle y répond par « Ok, … ».
	// Le rappel de ne citer que les extraits reste dans le titre, au plus près de la question.
	fmt.Fprintf(&b, "Extraits du livret (seule source autorisée) :\n---\n%s\n---\n\n", ctxText)
	if len(history) > 0 {
		b.WriteString("Questions précédentes :\n")
		for _, turn := range history {
			b.WriteString("- " + turn.Question + "\n")
		}
		fmt.Fprintf(&b, "Dernière réponse donnée : %s\n\n", history[len(history)-1].Answer)
	}

	b.WriteString("Question : " + question)
	return []Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: b.String()},
	}
}

// chatContentText extrait le texte de la réponse : `content` est soit une
// chaîne, soit un tableau de chunks dont seuls les chunks "text" sont gardés
// (les chunks de raisonnement "thinking" ne sont pas montrés à l'utilisateur).
func chatContentText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}

	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, nil
	}

	var chunks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &chunks); err != nil {
		return "", fmt.Errorf("contenu de réponse inattendu : %w", err)
	}

	var b strings.Builder
	for _, c := range chunks {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}

	return b.String(), nil
}

func (m *Client) queryChat(ctx context.Context, llmProvider chatProvider, maxRetries int, req chatRequest, onToken func(string)) (Response, error) {
	if llmProvider.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, llmProvider.timeout)
		defer cancel()
	}

	req.Model = llmProvider.model
	req.Stream = onToken != nil
	body, _ := json.Marshal(req)

	headers := map[string]string{}
	if llmProvider.apiKey != "" {
		headers["Authorization"] = "Bearer " + llmProvider.apiKey
	}

	resp, err := postJSONWithRetry(ctx, m.client, llmProvider.pacer, llmProvider.name, llmProvider.url, headers, body, maxRetries)
	if err != nil {
		return Response{}, err
	}

	defer resp.Body.Close()

	if onToken != nil {
		return readChatStream(llmProvider.name, resp.Body, onToken)
	}

	var result chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return Response{}, fmt.Errorf("%s: %w", llmProvider.name, err)
	}

	if len(result.Choices) == 0 {
		return Response{}, fmt.Errorf("%s: pas de réponse", llmProvider.name)
	}

	choice := result.Choices[0]
	answer, err := chatContentText(choice.Message.Content)

	if err != nil {
		return Response{}, fmt.Errorf("%s: %w", llmProvider.name, err)
	}

	if strings.TrimSpace(answer) == "" {
		return Response{}, fmt.Errorf("%s: réponse vide (finish_reason=%s)", llmProvider.name, choice.FinishReason)
	}

	if choice.FinishReason == "length" {
		log.Printf("[WARN] %s - réponse tronquée à %d tokens (id=%s)", llmProvider.name, req.MaxTokens, result.ID)
	}

	return Response{
		Answer: answer,
		Model:  result.Model,
		Tokens: &Usage{
			Prompt:     result.Usage.PromptTokens,
			Completion: result.Usage.CompletionTokens,
			Total:      result.Usage.TotalTokens,
		},
	}, nil
}

// ── Streaming (Server-Sent Events) ──────────────────────

// chatStreamChunk : un événement « data: » du flux chat/completions.
type chatStreamChunk struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			// Chaîne ou tableau de chunks, comme Message.Content
			Content json.RawMessage `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	// Usage : présent dans le dernier événement (Mistral, llama.cpp), sinon absent
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// readChatStream lit un flux SSE chat/completions, transmet chaque fragment de
// texte à onToken et retourne la réponse complète.
func readChatStream(provider string, body io.Reader, onToken func(string)) (Response, error) {
	var (
		answer       strings.Builder
		model, id    string
		finishReason string
		tokens       *Usage
	)

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue // lignes vides, commentaires « : keep-alive », event:…
		}

		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			break
		}

		var chunk chatStreamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return Response{}, fmt.Errorf("%s: flux invalide : %w", provider, err)
		}

		if chunk.Model != "" {
			model = chunk.Model
		}

		if chunk.ID != "" {
			id = chunk.ID
		}

		if chunk.Usage != nil {
			tokens = &Usage{
				Prompt:     chunk.Usage.PromptTokens,
				Completion: chunk.Usage.CompletionTokens,
				Total:      chunk.Usage.TotalTokens,
			}
		}
		for _, choice := range chunk.Choices {
			text, err := chatContentText(choice.Delta.Content)
			if err != nil {
				return Response{}, fmt.Errorf("%s: %w", provider, err)
			}

			if text != "" {
				answer.WriteString(text)
				onToken(text)
			}

			if choice.FinishReason != nil && *choice.FinishReason != "" {
				finishReason = *choice.FinishReason
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return Response{}, fmt.Errorf("%s: flux interrompu : %w", provider, err)
	}

	if strings.TrimSpace(answer.String()) == "" {
		return Response{}, fmt.Errorf("%s: réponse vide (finish_reason=%s)", provider, finishReason)
	}

	if finishReason == "length" {
		log.Printf("[WARN] %s - réponse tronquée à %d tokens (id=%s)", provider, llmMaxTokens, id)
	}

	return Response{Answer: answer.String(), Model: model, Tokens: tokens}, nil
}
