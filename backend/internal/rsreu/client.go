package rsreu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"

	"github.com/local/rsreu-schedule/internal/model"
)

var ErrUnavailable = errors.New("источник недоступен")

// ErrClientError — HTTP 4xx (кроме 429): повторять бессмысленно.
var ErrClientError = errors.New("ошибка клиента HTTP 4xx")

// ErrNoTable — страница настоящая, но таблицы расписания нет (каникулы/пустая
// неделя): валидный пустой результат, а не сбой источника.
var ErrNoTable = errors.New("пустая неделя: таблицы расписания нет")

type Client struct {
	BaseURL string
	UA      string
	Timeout time.Duration
	Retries int
	httpc   *http.Client
}

func New(baseURL, ua string, timeout time.Duration, retries int) *Client {
	return &Client{BaseURL: baseURL, UA: ua, Timeout: timeout, Retries: retries,
		httpc: &http.Client{
			Timeout: timeout,
			// дефолтных 2 idle-соединений на хост не хватает параллельным воркерам
			Transport: &http.Transport{
				MaxIdleConns:        32,
				MaxIdleConnsPerHost: 16,
				IdleConnTimeout:     90 * time.Second,
			},
		}}
}

type Week struct {
	Start   time.Time
	End     time.Time
	Lessons []model.Lesson
}

func (c *Client) FetchWeek(ctx context.Context, faculty, group string, weekStart time.Time, loc *time.Location) (Week, error) {
	u := fmt.Sprintf("%s?faculty=%s&group=%s&date=%s", c.BaseURL,
		url.QueryEscape(faculty), url.QueryEscape(group), weekStart.Format(model.DateFormat))

	var body string
	var lastErr error

	for attempt := 0; attempt <= c.Retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Week{}, ctx.Err()
			case <-time.After(time.Duration(attempt*2) * time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return Week{}, err
		}
		req.Header.Set("User-Agent", c.UA)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		req.Header.Set("Accept-Language", "ru,en;q=0.8")

		resp, err := c.httpc.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 429 {
				lastErr = fmt.Errorf("%w: HTTP %d", ErrClientError, resp.StatusCode)
				break // 4xx не ретраим
			}
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		body, lastErr = string(b), nil
		break
	}
	if lastErr != nil {
		return Week{}, fmt.Errorf("%w: %w", ErrUnavailable, lastErr)
	}
	w, err := ParseWeek(body, weekStart, loc)
	if errors.Is(err, ErrNoTable) {
		return Week{Start: weekStart, End: weekStart.AddDate(0, 0, 6)}, nil
	}
	return w, err
}

// FetchGroupPage — страница группы без date: таблица текущей недели + select
// со всеми доступными датами. Один запрос вместо двух на группу.
func (c *Client) FetchGroupPage(ctx context.Context, faculty, group string) (string, error) {
	u := fmt.Sprintf("%s?faculty=%s&group=%s", c.BaseURL,
		url.QueryEscape(faculty), url.QueryEscape(group))
	var lastErr error
	for attempt := 0; attempt <= c.Retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Duration(attempt*2) * time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", c.UA)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		resp, err := c.httpc.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 429 {
				lastErr = fmt.Errorf("%w: HTTP %d", ErrClientError, resp.StatusCode)
				break
			}
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		return string(b), nil
	}
	return "", fmt.Errorf("%w: %w", ErrUnavailable, lastErr)
}

// ParseWeeks — доступные недели группы из select[name=date] (ISO-понедельники).
// Диапазон у каждой группы/семестра свой, фиксированного числа недель нет.
func ParseWeeks(htmlStr string) []string {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlStr))
	if err != nil {
		return nil
	}
	out := []string{}
	doc.Find(`select[name="date"] option`).Each(func(_ int, o *goquery.Selection) {
		v, ok := o.Attr("value")
		if !ok || v == "" {
			return
		}
		if _, err := time.Parse(model.DateFormat, v); err == nil {
			out = append(out, v)
		}
	})
	return out
}

// ─────────── парсинг ───────────

var (
	timeRe   = regexp.MustCompile(`\b\d{1,2}:\d{2}\b`)
	dateRe   = regexp.MustCompile(`(\d{1,2})\s+([А-Яа-яЁё]+)`)
	kindRe   = regexp.MustCompile(`^(Лек|Лаб|Упр|Пр|Контр|Экз|Зач|Конс|Сам|Орг|Курс|Тест)\.?$`)
	kindPref = regexp.MustCompile(`^(Лек|Лаб|Упр|Пр|Контр|Экз|Зач|Конс|Сам|Орг|Курс|Тест)\.\s+`)
	subRe    = regexp.MustCompile(`(?i)(?:п\.?\s*г\.?|п/г|подгруппа)\s*(\d+)`)
	audRe    = regexp.MustCompile(`(?i)ауд\.?\s*([^,]+)`)
	teachRe  = regexp.MustCompile(`(?i)(ст\.\?\s*преп\.|доц\.|проф\.|асс\.|преп\.)\s*([^,]+)`)
	placeRe  = regexp.MustCompile(`(?i)(стадион|спортзал|спорт\.|корпус|кафедр|дистанционн|онлайн|сдо|zoom|teams|полигон|лаборатория)`)
	months   = map[string]int{
		"января": 1, "февраля": 2, "марта": 3, "апреля": 4, "мая": 5, "июня": 6,
		"июля": 7, "августа": 8, "сентября": 9, "октября": 10, "ноября": 11, "декабря": 12,
	}
)

func ParseWeek(htmlStr string, weekStart time.Time, loc *time.Location) (Week, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlStr))
	if err != nil {
		return Week{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}

	// выбираем таблицу, где в первом столбце больше всего «времён»
	var table *goquery.Selection
	best := 0
	doc.Find("table").Each(func(_ int, t *goquery.Selection) {
		score := 0
		t.Find("tr").Each(func(_ int, r *goquery.Selection) {
			cells := r.ChildrenFiltered("td,th")
			if cells.Length() == 0 {
				return
			}
			if len(timeRe.FindAllString(nodeText(cells.First()), -1)) >= 2 {
				score++
			}
		})
		if score > best {
			best, table = score, t
		}
	})
	if table == nil || best == 0 {
		if doc.Find(`select[name="faculty"]`).Length() > 0 {
			return Week{}, ErrNoTable
		}
		return Week{}, fmt.Errorf("%w: таблица расписания не найдена", ErrUnavailable)
	}

	rows := table.Find("tr")
	header := rows.First().ChildrenFiltered("td,th")
	n := header.Length()
	dates := make([]time.Time, 0, n)
	header.Each(func(i int, c *goquery.Selection) {
		if i == 0 {
			return
		}
		dates = append(dates, headerDate(nodeText(c), weekStart, i-1, loc))
	})

	w := Week{Start: weekStart, End: weekStart.AddDate(0, 0, 6)}
	rows.Each(func(_ int, r *goquery.Selection) {
		cells := r.ChildrenFiltered("td,th")
		if cells.Length() < 2 {
			return
		}
		tt := timeRe.FindAllString(nodeText(cells.First()), 2)
		if len(tt) < 2 {
			return
		}
		start, end := normTime(tt[0]), normTime(tt[1])
		cells.Each(func(i int, c *goquery.Selection) {
			if i == 0 || i-1 >= len(dates) {
				return
			}
			w.Lessons = append(w.Lessons, parseCell(nodeText(c), dates[i-1].Format(model.DateFormat), start, end)...)
		})
	})
	return w, nil
}

func headerDate(text string, weekStart time.Time, col int, loc *time.Location) time.Time {
	m := dateRe.FindStringSubmatch(strings.ToLower(text))
	if len(m) == 3 {
		if mon, ok := months[m[2]]; ok {
			day, _ := strconv.Atoi(m[1])
			anchor := weekStart.AddDate(0, 0, 3)
			best := time.Time{}
			bestDiff := 1 << 30
			for _, y := range []int{anchor.Year() - 1, anchor.Year(), anchor.Year() + 1} {
				d := time.Date(y, time.Month(mon), day, 0, 0, 0, 0, loc)
				diff := int(d.Sub(anchor).Hours() / 24)
				if diff < 0 {
					diff = -diff
				}
				if diff < bestDiff {
					best, bestDiff = d, diff
				}
			}
			if bestDiff < 40 {
				return best
			}
		}
	}
	return weekStart.AddDate(0, 0, col) // fallback: колонка = день недели
}

func parseCell(text, date, start, end string) []model.Lesson {
	lines := []string{}
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return nil
	}

	// режем ячейку на блоки по маркерам типа занятия
	type block struct {
		kind  string
		lines []string
	}
	blocks := []block{}
	for _, l := range lines {
		switch {
		case kindRe.MatchString(l):
			blocks = append(blocks, block{kind: strings.TrimSuffix(l, ".")})
		case kindPref.MatchString(l):
			k := kindPref.FindString(l)
			blocks = append(blocks, block{
				kind:  strings.TrimSuffix(strings.TrimSpace(k), "."),
				lines: []string{strings.TrimSpace(strings.TrimPrefix(l, k))},
			})
		default:
			if len(blocks) == 0 {
				blocks = append(blocks, block{})
			}
			blocks[len(blocks)-1].lines = append(blocks[len(blocks)-1].lines, l)
		}
	}

	out := make([]model.Lesson, 0, len(blocks))
	for i, b := range blocks {
		raw := strings.Join(b.lines, " ")
		if strings.TrimSpace(raw) == "" {
			continue
		}
		l := model.Lesson{Date: date, Start: start, End: end, Kind: b.kind, Raw: raw, Slot: i}
		s := " " + raw + " "

		if m := subRe.FindStringSubmatch(s); len(m) == 2 {
			l.Subgroup = m[1]
			s = strings.Replace(s, m[0], " ", 1)
		}
		if m := audRe.FindStringSubmatch(s); len(m) == 2 {
			l.Room = "ауд. " + trimTail(m[1])
			s = strings.Replace(s, m[0], " ", 1)
		}
		if m := teachRe.FindStringSubmatch(s); len(m) == 3 {
			l.Teacher = strings.TrimSpace(m[1] + " " + strings.TrimSpace(m[2]))
			s = strings.Replace(s, m[0], " ", 1)
		}
		parts := cleanParts(s)
		if l.Room == "" && len(parts) > 1 && placeRe.MatchString(parts[len(parts)-1]) {
			l.Room = trimTail(parts[len(parts)-1])
			parts = parts[:len(parts)-1]
		}
		l.Subject = strings.Join(parts, ", ")
		if l.Subject == "" {
			l.Subject = strings.TrimSpace(raw)
		}
		out = append(out, l)
	}
	return out
}

func cleanParts(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// на сайте рядом с аудиторией висит служебный бейдж-одиночка ("C"/"С")
func trimTail(s string) string {
	f := strings.Fields(strings.TrimSpace(s))
	if n := len(f); n > 1 {
		last := f[n-1]
		if last == "C" || last == "С" || last == "c" || last == "с" {
			f = f[:n-1]
		}
	}
	return strings.Join(f, " ")
}

func normTime(t string) string {
	p := strings.Split(t, ":")
	h, _ := strconv.Atoi(p[0])
	return fmt.Sprintf("%02d:%s", h, p[1])
}

// nodeText превращает <br>/блочные теги в переводы строк
func nodeText(sel *goquery.Selection) string {
	if sel.Length() == 0 {
		return ""
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		if n.Type == html.ElementNode {
			switch n.Data {
			case "br":
				b.WriteString("\n")
			case "p", "div", "li", "tr", "td", "th":
				defer b.WriteString("\n")
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, n := range sel.Nodes {
		walk(n)
	}
	s := strings.ReplaceAll(b.String(), "\u00a0", " ")
	s = regexp.MustCompile(`[ \t]+`).ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// MondayOf — понедельник недели для даты
func MondayOf(t time.Time) time.Time {
	d := (int(t.Weekday()) + 6) % 7
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location()).AddDate(0, 0, -d)
}
