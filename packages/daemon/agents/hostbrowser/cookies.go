//go:build !js

package hostbrowser

import (
	"context"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/storage"
	"github.com/chromedp/chromedp"
)

// cookies returns the cookies of a browser context in the form in which giveCookies puts them back. The browser stops whenever nobody uses it, which must not sign a session out that goes on.
func (r *run) cookies(ctx context.Context, id cdp.BrowserContextID) ([]*network.CookieParam, error) {
	res, err := chromedp.CallBrowser(ctx, storage.GetCookies, storage.GetCookiesParams{BrowserContextID: id})
	if err != nil {
		return nil, err
	}
	var kept []*network.CookieParam
	for _, c := range res.Cookies {
		if c.PartitionKeyOpaque {
			continue
		}
		p := &network.CookieParam{
			Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path, Secure: c.Secure, HTTPOnly: c.HTTPOnly,
			SameSite: c.SameSite, Priority: c.Priority, SourceScheme: c.SourceScheme, SourcePort: c.SourcePort, PartitionKey: c.PartitionKey,
		}
		if !c.Session {
			p.Expires = cdp.TimeSinceEpoch(c.Expires)
		}
		kept = append(kept, p)
	}
	return kept, nil
}

// giveCookies puts cookies back. When Chrome refuses one, each goes in by itself, so that it costs no other.
func (r *run) giveCookies(id cdp.BrowserContextID, cookies []*network.CookieParam) {
	if len(cookies) == 0 {
		return
	}
	set := func(cookies ...*network.CookieParam) error {
		ctx, cancel := context.WithTimeout(r.ctx, stopTimeout)
		defer cancel()
		_, err := chromedp.CallBrowser(ctx, storage.SetCookies, storage.SetCookiesParams{Cookies: cookies, BrowserContextID: id})
		return err
	}
	if set(cookies...) == nil {
		return
	}
	for _, c := range cookies {
		if set(c) != nil && r.ctx.Err() != nil {
			return
		}
	}
}
