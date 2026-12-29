package state

import (
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/widget"
	"github.com/yldm-ai/kaji/apps/internal/locales"
)

const (
	// LiveWidgetKind is the kind of nsgo.yaml's Home Screen widget.
	LiveWidgetKind = "sessions"
	// liveWidgetRefresh is how old the time a widget shows may grow while the app runs.
	liveWidgetRefresh = 5 * time.Minute
	// liveWidgetRows is how many sessions a medium widget lists at the standard text sizes.
	liveWidgetRows = 3
)

// publishWidget shows v in the widgets: titles and states, never what a session was asked to run. A second entry replaces it once it is no longer current, as nothing else tells the widget that the app stopped running.
func (l *LiveState) publishWidget(v liveView) {
	if !widget.Available() {
		return
	}
	if v.none {
		if len(l.widgetShown) > 0 || l.hasWidgetKey || l.widgetAt.IsZero() {
			_ = widget.Update(LiveWidgetKind)
			l.widgetShown, l.hasWidgetKey, l.widgetAt = nil, false, v.now
		}
		return
	}
	if !v.ready {
		return
	}
	var list []liveSession
	for _, a := range v.sessions {
		if a.active() {
			list = append(list, a)
		}
	}
	if len(list) == 0 && v.unsure {
		// Sessions ran on a computer that is gone: that none runs is not known, so the last timeline goes stale instead.
		return
	}
	confirmed := v.confirmed
	for _, a := range list {
		if a.Confirmed.Before(confirmed) {
			confirmed = a.Confirmed
		}
	}
	key := makeLiveWidgetKey(v, list)
	if l.hasWidgetKey && key == l.widgetKey && confirmed.Sub(l.widgetAt) < liveWidgetRefresh && (v.visible || !confirmed.After(l.widgetAt)) {
		return
	}
	// What it shows apart from the time tells whether anything changed.
	bare := []widget.Entry{l.widgetEntry(v, list, "", false)}
	if reflect.DeepEqual(bare, l.widgetShown) && confirmed.Sub(l.widgetAt) < liveWidgetRefresh && (v.visible || !confirmed.After(l.widgetAt)) {
		l.widgetKey, l.hasWidgetKey = key, true
		return
	}
	asOf := liveClock(v.words, confirmed)
	stale := l.widgetEntry(v, list, asOf, true)
	stale.Date = confirmed.Add(liveStale)
	if widget.Update(LiveWidgetKind, l.widgetEntry(v, list, asOf, false), stale) == nil {
		l.widgetShown, l.widgetKey, l.hasWidgetKey, l.widgetAt = bare, key, true, confirmed
	}
}

func makeLiveWidgetKey(v liveView, list []liveSession) liveWidgetKey {
	key := liveWidgetKey{lang: v.lang, count: len(list), shown: v.widgetRows}
	for i := 0; i < len(list) && i < liveWidgetRows; i++ {
		a := list[i]
		since := a.timer(v.now)
		key.rows[i] = liveWidgetRowKey{
			serverID:      a.ServerID,
			id:            a.ID,
			title:         a.Title,
			kind:          a.Kind,
			timerUnixNano: since.UnixNano(),
			hasTimer:      !since.IsZero(),
		}
	}
	return key
}

// widgetRowsAt is how many sessions a medium widget lists at the system's text size, whatever the app's own is. The system draws a widget's text in that size and cuts what does not fit at both ends.
func widgetRowsAt(scale float32) int {
	switch {
	case scale > 1.5:
		return 1
	case scale > 1.15:
		return 2
	}
	return liveWidgetRows
}

// widgetEntry is the widget at one time; a stale one keeps the titles and says when they were true, without colors or running clocks.
func (l *LiveState) widgetEntry(v liveView, list []liveSession, asOf string, stale bool) widget.Entry {
	small, medium := l.widgetSmall(v, list, asOf, stale), l.widgetMedium(v, list, asOf, stale)
	e := widget.Entry{View: small, Families: map[widget.Family]widget.View{
		widget.Small: small, widget.Medium: medium,
		widget.Rectangular: l.widgetRectangular(v, list, asOf, stale), widget.Circular: l.widgetCircular(list, stale), widget.Inline: l.widgetInline(v, list, stale),
	}, URL: composeLink}
	if len(list) > 0 {
		e.URL = BuildSessionDeepLink(list[0].ServerID, list[0].ID)
	}
	return e
}

func liveCaption(text string, color widget.Color) widget.View {
	return widget.Text{Content: text, Style: widget.Style{TextStyle: widget.Caption, Color: color, MaxLines: 1}}
}

// liveCaptionFill takes the width its row has left. A Spacer beside a caption would take a share of the width first and cut the caption short.
func liveCaptionFill(text string, align widget.Align) widget.View {
	return widget.Text{Content: text, Style: widget.Style{TextStyle: widget.Caption, Color: widget.Secondary, MaxLines: 1, FillWidth: true, AlignItems: align}}
}

// liveDot is a state's dot, drawn alike by both systems.
func liveDot(k AttentionKind, stale bool) widget.View {
	color := liveColor(k)
	if stale {
		color = widget.Secondary
	}
	return widget.Symbol{Name: "circle.fill", Style: widget.Style{FontSize: 9, Color: color}}
}

func liveTimer(since time.Time, width core.Points) widget.View {
	return widget.Date{Time: since, Format: widget.Timer, Style: widget.Style{TextStyle: widget.Caption, Color: widget.Secondary, FontVariant: core.FontTabularNums, TextAlign: core.TextAlignEnd, AlignItems: widget.AlignEnd, MaxLines: 1, Width: width}}
}

func liveEmpty(words locales.Messages, asOf string) widget.View {
	return widget.Column{Style: widget.Style{Gap: 4, AlignItems: widget.AlignStart, FillWidth: true, FillHeight: true}, Children: []widget.View{
		widget.Text{Content: words.LiveNone(), Style: widget.Style{TextStyle: widget.Headline, MaxLines: 3}},
		widget.Spacer{},
		liveCompose(words),
		liveCaption(asOf, widget.Secondary),
	}}
}

// liveCompose opens the page of a new conversation. A small widget has one link alone, its entry's.
func liveCompose(words locales.Messages) widget.View {
	return widget.Row{Style: widget.Style{Gap: 4, Link: composeLink}, Children: []widget.View{
		widget.Symbol{Name: "plus", Style: widget.Style{TextStyle: widget.Caption, FontWeight: core.FontWeightSemibold}},
		widget.Text{Content: words.PhoneNewConversation(), Style: widget.Style{TextStyle: widget.Caption, FontWeight: core.FontWeightSemibold, MaxLines: 1}},
	}}
}

func (l *LiveState) widgetSmall(v liveView, list []liveSession, asOf string, stale bool) widget.View {
	if len(list) == 0 {
		return liveEmpty(v.words, asOf)
	}
	a := list[0]
	views := []widget.View{
		widget.Row{Style: widget.Style{Gap: 6}, Children: []widget.View{liveDot(a.Kind, stale), widget.Text{Content: a.Title, Style: widget.Style{TextStyle: widget.Headline, MaxLines: 3}}}},
		// The state has the whole width: beside the dot "Waiting for approval" was cut.
		widget.Text{Content: liveStateWord(v.words, a.Kind), Style: widget.Style{TextStyle: widget.Caption, Color: widget.Secondary, MaxLines: 2}},
		widget.Spacer{},
	}
	if n := len(list) - 1; n > 0 {
		views = append(views, liveCaption(v.words.LiveMore(strconv.Itoa(n)), widget.Secondary))
	}
	last := []widget.View{liveCaptionFill(asOf, widget.AlignStart)}
	if since := a.timer(v.now); !stale && !since.IsZero() {
		last = append(last, liveTimer(since, 56))
	}
	return widget.Column{Style: widget.Style{Gap: 5, AlignItems: widget.AlignStart, FillWidth: true, FillHeight: true}, Children: append(views, widget.Row{Style: widget.Style{FillWidth: true}, Children: last})}
}

func (l *LiveState) widgetMedium(v liveView, list []liveSession, asOf string, stale bool) widget.View {
	if len(list) == 0 {
		return liveEmpty(v.words, asOf)
	}
	var rows []widget.View
	shown := min(len(list), v.widgetRows)
	for _, a := range list[:shown] {
		row := []widget.View{
			liveDot(a.Kind, stale),
			widget.Column{Style: widget.Style{Gap: 1, AlignItems: widget.AlignStart, FillWidth: true}, Children: []widget.View{
				widget.Text{Content: a.Title, Style: widget.Style{TextStyle: widget.Subheadline, FontWeight: core.FontWeightSemibold, MaxLines: 1}},
				liveCaption(liveStateWord(v.words, a.Kind), widget.Secondary),
			}},
		}
		if since := a.timer(v.now); !stale && !since.IsZero() {
			row = append(row, liveTimer(since, 64))
		}
		rows = append(rows, widget.Row{Style: widget.Style{Gap: 8, FillWidth: true, Link: BuildSessionDeepLink(a.ServerID, a.ID)}, Children: row})
	}
	// A row offers its texts equal shares of its width, so the count and the time share one, and the link beside them is not cut.
	last := asOf
	if n := len(list) - shown; n > 0 {
		last = strings.Trim(v.words.LiveMore(strconv.Itoa(n))+" · "+asOf, " ·")
	}
	foot := []widget.View{liveCompose(v.words), liveCaptionFill(last, widget.AlignEnd)}
	return widget.Column{Style: widget.Style{Gap: 7, AlignItems: widget.AlignStart, FillWidth: true, FillHeight: true}, Children: append(rows, widget.Spacer{}, widget.Row{Style: widget.Style{Gap: 8, FillWidth: true}, Children: foot})}
}

// widgetRectangular is the Lock Screen's wide widget: the first session with its state, and how many more there are. The system draws it in one color.
func (l *LiveState) widgetRectangular(v liveView, list []liveSession, asOf string, stale bool) widget.View {
	style := widget.Style{Gap: 1, AlignItems: widget.AlignStart, FillWidth: true}
	title := widget.Style{TextStyle: widget.Headline, MaxLines: 1, Accented: true}
	if len(list) == 0 {
		title.MaxLines = 2
		return widget.Column{Style: style, Children: []widget.View{widget.Text{Content: v.words.LiveNone(), Style: title}}}
	}
	a := list[0]
	state := []widget.View{liveCaptionFill(liveStateWord(v.words, a.Kind), widget.AlignStart)}
	if since := a.timer(v.now); !stale && !since.IsZero() {
		state = append(state, liveTimer(since, 52))
	}
	last := ""
	if n := len(list) - 1; n > 0 {
		last = v.words.LiveMore(strconv.Itoa(n))
	}
	if stale {
		// The time takes the place of the count: what is old says so first.
		last = asOf
	}
	views := []widget.View{widget.Text{Content: a.Title, Style: title}, widget.Row{Style: widget.Style{Gap: 6, FillWidth: true}, Children: state}}
	if last != "" {
		views = append(views, liveCaption(last, widget.Secondary))
	}
	return widget.Column{Style: style, Children: views}
}

// widgetCircular is the Lock Screen's round widget: the most urgent state and how many sessions run or wait. There is no room to say how old a count is, so a stale one shows none.
func (l *LiveState) widgetCircular(list []liveSession, stale bool) widget.View {
	symbol, count := liveSymbol(AttentionWorking), "0"
	if len(list) > 0 {
		symbol, count = liveSymbol(list[0].Kind), strconv.Itoa(len(list))
	}
	if stale {
		count = "–"
	}
	return widget.Column{Style: widget.Style{Gap: 1, FillWidth: true, FillHeight: true}, Children: []widget.View{
		widget.Symbol{Name: symbol, Style: widget.Style{FontSize: 14, Accented: true}},
		widget.Text{Content: count, Style: widget.Style{TextStyle: widget.Headline, MaxLines: 1}},
	}}
}

// widgetInline is the line above the Lock Screen's clock, one text: the first session's state and title.
func (l *LiveState) widgetInline(v liveView, list []liveSession, stale bool) widget.View {
	text := v.words.LiveNone()
	if len(list) > 0 {
		text = list[0].Title
		if !stale {
			text = liveStateWord(v.words, list[0].Kind) + " · " + text
		}
	}
	return widget.Text{Content: text, Style: widget.Style{MaxLines: 1}}
}
