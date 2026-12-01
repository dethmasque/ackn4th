// Package fetch reads a small file to import, from a local path or an
// https URL: a role or a skill.
package fetch

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

var blobRE = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+)/blob/(.+)$`)

// Get reads src, a local path or an https URL, refusing more than max
// bytes; what names the kind of file in errors ("role file"). A github.com
// page for a file (…/blob/…) is read from its raw form.
func Get(ctx context.Context, src string, max int, what string) ([]byte, error) {
	if !strings.Contains(src, "://") {
		f, err := os.Open(src)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return capped(f, src, max, what)
	}
	u, err := url.Parse(src)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("%s: import from a file or an https:// URL", src)
	}
	if m := blobRE.FindStringSubmatch(src); m != nil {
		src = "https://raw.githubusercontent.com/" + m[1] + "/" + m[2] + "/" + m[3]
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", src, resp.Status)
	}
	return capped(resp.Body, src, max, what)
}

func capped(r io.Reader, src string, max int, what string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, int64(max)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > max {
		return nil, fmt.Errorf("%s: larger than %d KiB, so not a %s", src, max>>10, what)
	}
	return data, nil
}
