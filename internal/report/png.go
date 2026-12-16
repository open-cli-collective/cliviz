package report

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/chromedp/chromedp"
)

// ErrNoChrome means the images cannot be made here.
var ErrNoChrome = errors.New("no Chrome was found")

// PNG photographs dir/report.html in both themes, with the installed Chrome.
func PNG(ctx context.Context, dir string) error {
	path, err := filepath.Abs(filepath.Join(dir, "report.html"))
	if err != nil {
		return err
	}
	ctx, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	ctx, stopChrome := chromedp.NewContext(ctx)
	defer stopChrome()
	if err := chromedp.Do(ctx,
		chromedp.EmulateViewport(1080, 100, chromedp.EmulateScale(2)),
		chromedp.Navigate((&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()),
	); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			err = ErrNoChrome
		}
		return fmt.Errorf("open the card in Chrome (--no-png skips this): %w", err)
	}
	for _, theme := range []string{"light", "dark"} {
		if _, err := chromedp.Run(ctx, chromedp.Evaluate[string](fmt.Sprintf("document.documentElement.style.colorScheme = %q", theme))); err != nil {
			return err
		}
		png, err := chromedp.Run(ctx, chromedp.FullScreenshot(100))
		if err != nil {
			return fmt.Errorf("photograph the card: %w", err)
		}
		if err := replace(dir, "card-"+theme+".png", png); err != nil {
			return err
		}
	}
	return nil
}
