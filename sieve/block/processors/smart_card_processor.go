package processors

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"strings"
	"time"
)

// SmartCardProcessor handles the 'smart-card' block kind.
// It fetches Open Graph metadata for a URL and stores the result as block attrs.
// Image download is best-effort; failures are non-fatal.
type SmartCardProcessor struct {
	svc                      block.BlockServices
	block.FencedSerializer   // one shared YAML serialization — free
	block.FencedDeserializer // its mirror — recognise+parse the fenced form
}

func NewSmartCardProcessor(svc block.BlockServices) *SmartCardProcessor {
	return &SmartCardProcessor{svc: svc, FencedDeserializer: block.FencedDeserializer{Kind: "smart-card"}}
}
func (p *SmartCardProcessor) Kind() string { return p.FencedDeserializer.Kind }

func (p *SmartCardProcessor) Mode() block.BlockMode { return block.BlockModeBlock }

// AnswerCard offers a link card to a model writing an answer (block.AnswerKind):
// it lands PENDING and its own fetch job gives it the page's title, description
// and image.
func (p *SmartCardProcessor) AnswerCard() domain.AnswerCard {
	return domain.AnswerCard{
		Use:         "a web page the reader should visit, shown as a card with its title, description and image",
		Attrs:       map[string]string{"href": "the page's absolute http or https URL"},
		Example:     map[string]any{"href": "https://go.dev/doc/effective_go"},
		Waits:       "every link card, whose page is fetched",
		WaitsAlways: true,
	}
}

// AnswerSource takes a link card's URL, which must be an absolute http or
// https URL (block.AnswerKind).
func (p *SmartCardProcessor) AnswerSource(attrs block.AnswerAttrs) (block.AnswerSource, error) {
	s, err := attrs.Strings("href")
	if err != nil {
		return block.AnswerSource{}, err
	}
	href := strings.TrimSpace(s["href"])
	u, err := url.Parse(href)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return block.AnswerSource{}, fmt.Errorf("href must be an absolute http or https URL")
	}
	return block.AnswerSource{Overrides: map[string]any{"href": href, "title": href}}, nil
}

func (p *SmartCardProcessor) InitAttrs(id string, overrides map[string]interface{}) map[string]interface{} {
	attrs := map[string]interface{}{
		"id":                id,
		"href":              "",
		"title":             "",
		"description":       "",
		"image":             "",
		"siteName":          "",
		"fetchedAt":         "",
		"status":            string(domain.BlockStatusPending),
		"createdAt":         time.Now().UTC().Format(time.RFC3339),
		"completedAt":       "",
		"error":             "",
		"supportsEmbedding": true,
	}
	for k, v := range overrides {
		if k == "id" {
			continue
		}
		attrs[k] = v
	}
	// Complete-vs-pending predicate MUST mirror DescribeJob: no href ⇒ no fetch job
	// ⇒ born COMPLETE (never dispatched); an href present ⇒ PENDING.
	if href, _ := attrs["href"].(string); href == "" {
		attrs["status"] = string(domain.BlockStatusComplete)
	}
	return attrs
}

// IsSupportedContent claims a copied card (round-trip: paste + extract) and any
// view carrying an ordinary link — bare URL, markdown link, or rendered <a> — as a
// TRANSFORM only. A pasted URL is NOT claimed for paste: it stays an ordinary
// markdown link, and the card is reached by an explicit Transform (#67). Image URLs
// belong to smart-image.
func (p *SmartCardProcessor) IsSupportedContent(entries []block.ContentEntry) block.SupportedActions {
	if !block.ContentEntries(entries).Convertible() {
		return block.SupportedActions{Kind: p.Kind()}
	}
	for _, e := range entries {
		if e.IsSieveType(p) {
			return block.SupportedActions{Kind: p.Kind(), Actions: []block.Action{block.ActionPaste, block.ActionExtract}}
		}
		if l := e.Link(); !l.IsZero() && !isImageURL(l.Href) {
			return block.SupportedActions{Kind: p.Kind(), Actions: []block.Action{block.ActionTransform}}
		}
	}
	return block.SupportedActions{Kind: p.Kind()}
}

func (p *SmartCardProcessor) Transform(entries []block.ContentEntry, uuid, blockID string, action block.Action) map[string]interface{} {
	for _, e := range entries {
		if e.IsSieveType(p) {
			return p.stripFetchState(e.AsAttrsForNewBlock(p))
		}
		l := e.Link()
		if l.IsZero() || isImageURL(l.Href) {
			continue
		}
		overrides := map[string]interface{}{"href": l.Href}
		if l.Label != "" {
			// The link's own text is the best title we have until the OG fetch lands.
			overrides["title"] = l.Label
		}
		return overrides
	}
	return nil
}

// stripFetchState removes the fetch job's OUTPUT attrs from a copied card's
// overrides. `image` is the one that must go: the OG image is stored as an asset
// named after the ORIGINAL block and addressed RELATIVE to the document holding
// it, so a copy inheriting it reads another block's file — and in another
// document, a file that is not there. Dropping the status family with it leaves
// InitAttrs to treat the copy as newborn: an href present ⇒ PENDING ⇒ its own
// fetch ⇒ its own image. The authored face (title, description, siteName) stays,
// so the copy shows something until that lands.
func (p *SmartCardProcessor) stripFetchState(attrs map[string]interface{}) map[string]interface{} {
	for _, k := range []string{"image", "status", "completedAt", "fetchedAt", "error"} {
		delete(attrs, k)
	}
	return attrs
}

func (p *SmartCardProcessor) OnChange(_ *domain.SieveBlock) {}

func (p *SmartCardProcessor) smartCardLabel(blk *domain.SieveBlock) string {
	href, _ := blk.Attrs["href"].(string)
	if href == "" {
		return "Fetching link…"
	}
	if u, err := url.Parse(href); err == nil && u.Host != "" {
		return "Fetching " + u.Hostname()
	}
	return "Fetching link…"
}

// smartCardFetch is Work's result: the OG metadata plus a best-effort image ref.
type smartCardFetch struct {
	preview  domain.LinkPreviewResult
	imageRef string
}

func (p *SmartCardProcessor) BuildContext(blk domain.SieveBlock, doc block.ContainerView, _ map[string]bool) block.AIContext {
	href, _ := blk.Attrs["href"].(string)
	if href == "" {
		return block.AIContext{}
	}
	title, _ := blk.Attrs["title"].(string)
	desc, _ := blk.Attrs["description"].(string)
	site, _ := blk.Attrs["siteName"].(string)

	var sb strings.Builder
	sb.WriteString("Link: " + href + "\n")
	if title != "" {
		sb.WriteString("Title: " + title + "\n")
	}
	if site != "" {
		sb.WriteString("Source: " + site + "\n")
	}
	if desc != "" {
		sb.WriteString("Description: " + desc + "\n")
	}
	return doc.NodeContext(blk.ID, sb.String())
}

// DescribeJob declares the OG-metadata fetch job, or nil when there is no href to
// fetch (the block is born COMPLETE by InitAttrs — same empty-href predicate). The
// blocking network work (OG fetch + best-effort image download) lives in Work;
// Apply writes the attrs, mirroring the old RunJob body.
func (p *SmartCardProcessor) DescribeJob(jctx block.JobContext) *block.ProcessorJob {
	blk := jctx.Block
	uuid, id := jctx.UUID, blk.ID
	href, _ := blk.Attrs["href"].(string)

	if href == "" {
		return nil // no href: no fetch job (created COMPLETE)
	}

	return &block.ProcessorJob{
		Category: block.CategoryDefault,
		Label:    p.smartCardLabel(blk),
		Job: services.NewJob(jctx.JobID, func() (any, error) {
			result := p.svc.LinkPreview.FetchFull(href)
			imageRef := ""
			if result.OGImageURL != "" && p.svc.Assets != nil && p.svc.Documents != nil {
				if ref, err := p.downloadImage(uuid, id, result.OGImageURL); err == nil {
					imageRef = ref
				}
				// image download failure is non-fatal
			}
			return smartCardFetch{preview: result, imageRef: imageRef}, nil
		}),
		Apply: func(result any, b *domain.SieveBlock) {
			f := result.(smartCardFetch)
			now := time.Now().UTC().Format(time.RFC3339)
			if f.preview.Title != "" {
				b.Attrs["title"] = f.preview.Title // else keep the link's own text
			}
			b.Attrs["description"] = f.preview.Description
			b.Attrs["siteName"] = f.preview.SiteName
			if f.imageRef != "" {
				b.Attrs["image"] = f.imageRef
			}
			b.Attrs["status"] = string(domain.BlockStatusComplete)
			b.Attrs["completedAt"] = now
			b.Attrs["fetchedAt"] = now
		},
	}
}

func (p *SmartCardProcessor) downloadImage(uuid, blockID, imageURL string) (string, error) {
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Get(imageURL)
	if err != nil {
		return "", fmt.Errorf("fetch image: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch image: status %d", resp.StatusCode)
	}

	// Read image with a 5MB size limit to prevent memory exhaustion
	limitReader := io.LimitReader(resp.Body, 5*1024*1024)
	data, err := io.ReadAll(limitReader)
	if err != nil {
		return "", fmt.Errorf("read image body: %w", err)
	}

	asset, err := p.svc.Assets.Save(uuid, blockID+"-img", data)
	if err != nil {
		return "", fmt.Errorf("save image asset: %w", err)
	}
	return domain.NewLeafAddress(uuid, asset.Key()).String(), nil
}

func (p *SmartCardProcessor) MarkdownRepresentation(blk domain.SieveBlock, _ string) string {
	href, _ := blk.Attrs["href"].(string)
	if href == "" {
		return ""
	}
	title, _ := blk.Attrs["title"].(string)
	if strings.TrimSpace(title) == "" {
		title = href
	}
	siteName, _ := blk.Attrs["siteName"].(string)
	description, _ := blk.Attrs["description"].(string)

	var sb strings.Builder
	sb.WriteString("### [" + strings.TrimSpace(title) + "](" + href + ")")
	if strings.TrimSpace(siteName) != "" {
		sb.WriteString("\n*" + strings.TrimSpace(siteName) + "*")
	}
	if strings.TrimSpace(description) != "" {
		sb.WriteString("\n\n" + strings.TrimSpace(description))
	}
	return sb.String()
}

// The slots a card's text lives in, as its segments' locators name them.
const (
	SmartCardNameLocator        = "name"
	SmartCardDescriptionLocator = "description"
	SmartCardHrefLocator        = "href"
)

// NormalisedText makes a card a TextBearer, READ-ONLY: the site's name and the
// page's title as one label, a line each, then the description and the address,
// in the order the card shows them. It is no TextUpdater, since what a card says
// was taken from its page.
func (p *SmartCardProcessor) NormalisedText(blk *domain.SieveBlock) []domain.TextSegment {
	if blk == nil {
		return nil
	}
	site, _ := blk.Attrs["siteName"].(string)
	name, _ := blk.Attrs["title"].(string)
	if site != "" && name != "" {
		name = site + "\n" + name
	} else if name == "" {
		name = site
	}
	description, _ := blk.Attrs["description"].(string)
	href, _ := blk.Attrs["href"].(string)
	return []domain.TextSegment{
		{Locator: SmartCardNameLocator, Text: name, Class: domain.TextClassLabel},
		{Locator: SmartCardDescriptionLocator, Text: description, Class: domain.TextClassCaption},
		{Locator: SmartCardHrefLocator, Text: href, Class: domain.TextClassKey},
	}
}
