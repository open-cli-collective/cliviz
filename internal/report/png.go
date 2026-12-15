package report

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/chromedp/chromedp"
)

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
		if err := os.WriteFile(filepath.Join(dir, "card-"+theme+".png"), png, 0o644); err != nil {
			return err
		}
	}
	return nil
}
