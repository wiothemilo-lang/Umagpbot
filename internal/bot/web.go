package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
	"github.com/wiothemilo-lang/Umagpbot/internal/search"
)

var webEscapes = strings.NewReplacer("\\", "\\\\", "*", "\\*", "_", "\\_", "`", "\\`", "~", "\\~", "[", "\\[", "]", "\\]", "<", "‹", ">", "›", "@", "＠", "|", "\\|", "#", "\\#", "://", "：//")

func webPlain(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || unicode.IsControl(r) && r != '\n' {
			return -1
		}
		return r
	}, s)
	return domain.ClipUTF16(webEscapes.Replace(strings.TrimSpace(s)), limit)
}

// Keep the question intact for Gemini, but remove conversational filler from
// automatically generated keywords. Explicit keywords are never rewritten.
var filler = regexp.MustCompile(`(?i)(?:^|\s)(?:cho mình biết|cho tôi biết|giúp mình|hãy tìm|giải thích|là gì|là ai|như thế nào|ở đâu|có gì|mới nhất|hôm nay|what is|who is|tell me about|please)(?:[?!.]*$|\s)`)

func webKeywords(question string) string {
	keywords := strings.Join(strings.Fields(question), " ")
	for range 2 {
		keywords = strings.TrimSpace(filler.ReplaceAllString(keywords, " "))
	}
	keywords = strings.Trim(keywords, " ?!.,:;\n\t")
	if keywords == "" {
		keywords = question
	}
	return domain.Clip(keywords, search.MaxKeywords)
}

func (b *Bot) webCommand(r *Request, name string) error {
	q := strings.TrimSpace(r.String("cau_hoi", ""))
	keywords := strings.TrimSpace(r.String("tu_khoa", ""))
	page := strings.TrimSpace(r.String("link", ""))
	scope := r.String("nguon", "")
	if name == "web-search" {
		if scope == "" {
			scope = "web"
		}
		if err := remote.ValidateWebText(keywords, search.MaxKeywords); err != nil {
			return err
		}
		if err := b.limited(r.User.ID, "search", 10*time.Second); err != nil {
			return err
		}
		report, err := b.Search.Search(r.Ctx, keywords, scope)
		if err != nil {
			return err
		}
		return replySources(r, "Kết quả tìm kiếm", "Mở nguồn theo số bên dưới. Dùng `/ask-web` để hỏi Gemini về một trang.", report, true)
	}
	if err := remote.ValidateWebText(q, search.MaxQuestion); err != nil {
		return err
	}
	if page != "" {
		if keywords != "" || scope != "" {
			return errors.New("khi dùng link, chỉ điền cau_hoi và link; bỏ trống tu_khoa và nguon")
		}
		link, err := remote.PublicPage(page)
		if err != nil {
			return err
		}
		if err = b.limited(r.User.ID, "ai", 10*time.Second); err != nil {
			return err
		}
		answer, err := b.AI.ReadPage(r.Ctx, q, link)
		if err != nil {
			var he *remote.HTTPError
			if errors.As(err, &he) {
				return errors.New("Gemini chưa đọc được trang này. Hãy thử một bài công khai khác hoặc bỏ link để tìm theo từ khóa")
			}
			return err
		}
		report := search.Report{Results: []search.Result{{URL: link, Title: "Trang bạn cung cấp", Provider: "Gemini URL Context"}}, Checked: time.Now()}
		err = replySources(r, "Gemini · Đọc trang web", webPlain(answer, 2200), report, false)
		if err == nil && b.webPages.Add(1) == 1 {
			slog.Info("UmaGP first Gemini URL Context reply delivered")
		}
		return err
	}
	if keywords != "" {
		if err := remote.ValidateWebText(keywords, search.MaxKeywords); err != nil {
			return err
		}
		if scope == "" {
			scope = "web"
		}
	}
	if scope == "" {
		gameScope, timely := search.QueryIntent(q)
		scope = "web"
		if gameScope != "" && timely {
			scope = gameScope
		}
	}
	if keywords == "" {
		keywords = q
		if scope == "web" {
			keywords = webKeywords(q)
		}
	}
	if err := b.limited(r.User.ID, "ai", 10*time.Second); err != nil {
		return err
	}
	return b.askSources(r, q, keywords, scope)
}

func (b *Bot) askSources(r *Request, question, keywords, scope string) error {
	if err := remote.ValidateWebText(question, search.MaxQuestion); err != nil {
		return err
	}
	report, err := b.Search.Live(r.Ctx, keywords, scope)
	if err != nil {
		return err
	}
	points, err := b.AI.SummarizeWeb(r.Ctx, question, report.Checked, report.Evidence())
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return err
		}
		note := "Gemini chưa thể tổng hợp. Bạn có thể đọc trực tiếp các nguồn bên dưới."
		switch {
		case errors.Is(err, remote.ErrNoEvidence):
			note = "Chưa đủ căn cứ để trả lời có trích dẫn. Hãy thử từ khóa cụ thể hơn hoặc gửi link bài viết."
		case b.AI.Key == "":
			note = "Gemini chưa được cấu hình. Đây là các nguồn tìm được."
		case strings.Contains(err.Error(), "429"), strings.Contains(err.Error(), "lượt Gemini"):
			note = err.Error() + ". Bạn vẫn có thể mở các nguồn bên dưới."
		}
		if err := replySources(r, "Nguồn tham khảo", note, report, true); err != nil {
			return err
		}
		b.webFallbacks.Add(1)
		return nil
	}
	lines := make([]string, 0, len(points))
	for i := range report.Results {
		report.Results[i].Excerpt = ""
	}
	for _, point := range points {
		if point.Source < 1 || point.Source > len(report.Results) {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s **[%d]**", webPlain(point.Text, 400), point.Source))
		item := &report.Results[point.Source-1]
		if item.Excerpt == "" {
			item.Excerpt = "“" + point.Quote + "”"
		}
	}
	if _, timely := search.QueryIntent(question); timely && scope == "web" {
		lines = append(lines, "Chỉ mục web không cung cấp ngày đăng. Hãy mở bài gốc để kiểm tra thời điểm cập nhật.")
	}
	if len(lines) == 0 {
		if err := replySources(r, "Nguồn tham khảo", "Chưa đủ căn cứ để trả lời có trích dẫn. Hãy thử từ khóa cụ thể hơn hoặc gửi link bài viết.", report, true); err != nil {
			return err
		}
		b.webFallbacks.Add(1)
		return nil
	}
	err = replySources(r, "Gemini · Tra cứu có nguồn", strings.Join(lines, "\n\n"), report, true)
	if err == nil && b.webCited.Add(1) == 1 {
		slog.Info("UmaGP first cited Gemini reply delivered")
	}
	return err
}

// Only URLs returned by the providers (or the one explicitly supplied page)
// become clickable. The model cannot choose a destination or send a mention.
func replySources(r *Request, title, description string, report search.Report, showExcerpts bool) error {
	if len(report.Results) == 0 || len(report.Results) > search.MaxResults {
		return search.ErrNoResults
	}
	if len(report.Unavailable) > 0 {
		description += "\n\nChưa kết nối được: " + strings.Join(report.Unavailable, ", ") + "."
	}
	var newest time.Time
	allDated := true
	for _, item := range report.Results {
		allDated = allDated && !item.Published.IsZero()
		if item.Published.After(newest) {
			newest = item.Published
		}
	}
	if allDated && report.Checked.Sub(newest) >= 72*time.Hour {
		description += "\n\nThông báo mới nhất trong kết quả được đăng ngày " + newest.In(domain.VN).Format("02/01/2006") + ". Hãy kiểm tra thời hạn trong bài."
	}
	e := embed(title, domain.ClipUTF16(description, 2400))
	var links []discordgo.MessageComponent
	for i, item := range report.Results {
		link, err := remote.PublicPage(item.URL)
		if err != nil {
			return search.ErrUnavailable
		}
		u, _ := url.Parse(link)
		label := fmt.Sprintf("[%d] %s", i+1, webPlain(item.Title, 115))
		value := item.Provider + " · " + u.Hostname()
		switch item.Provider {
		case "Mwmbl":
			value += " · CC BY-NC-SA 4.0"
		case "Wikipedia EN", "Wikipedia VI":
			value += " · CC BY-SA 4.0"
		}
		if !item.Published.IsZero() {
			value += " · Đăng " + item.Published.In(domain.VN).Format("02/01/2006 15:04")
		}
		if showExcerpts && item.Excerpt != "" {
			value += "\n" + webPlain(item.Excerpt, 230)
		}
		e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: label, Value: domain.ClipUTF16(value, 470)})
		links = append(links, discordgo.Button{Style: discordgo.LinkButton, Label: fmt.Sprintf("Nguồn %d", i+1), URL: link})
	}
	e.Footer = &discordgo.MessageEmbedFooter{Text: "Tra cứu lúc " + report.Checked.In(domain.VN).Format("15:04:05 02/01/2006") + " UTC+7 · Nguồn có thể cập nhật chậm"}
	_, err := r.Reply("", e, []discordgo.MessageComponent{discordgo.ActionsRow{Components: links}})
	return err
}
