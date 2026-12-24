package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"ihc-fw/internal/certs"
)

// DefaultURL is where the releases are. GitHub's "latest" is the newest published
// release that is not marked as a trial version.
const DefaultURL = "https://github.com/ctih/IHCore/releases"

// ErrNone: there is no release, or the repository is not public.
var ErrNone = errors.New("no published version was found")

// Client asks for new versions. Nothing about the controller is sent.
type Client struct {
	URL  string // "" = DefaultURL
	Keys []ed25519.PublicKey
	HTTP *http.Client // nil = checked HTTPS with the certificates built in
}

func (c *Client) get(ctx context.Context, path string) (*http.Response, error) {
	base := strings.TrimRight(c.URL, "/")
	if base == "" {
		base = DefaultURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "IHCore")
	h := http.Client{}
	if c.HTTP != nil {
		h = *c.HTTP
	} else {
		h = *certs.HTTPClient(0)
	}
	h.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if via[0].URL.Scheme == "https" && r.URL.Scheme != "https" {
			return errors.New("redirected to an address without encryption")
		}
		return nil
	}
	res, err := h.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		if res.StatusCode == http.StatusNotFound {
			return nil, ErrNone
		}
		return nil, fmt.Errorf("the server answered %s", res.Status)
	}
	return res, nil
}

// Latest returns the newest version's description, with its signature checked.
func (c *Client) Latest(ctx context.Context) (Manifest, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	res, err := c.get(ctx, "latest/download/"+Name)
	if err != nil {
		return Manifest{}, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxText+1))
	if err != nil {
		return Manifest{}, err
	}
	if len(b) > maxText {
		return Manifest{}, ErrSignature
	}
	return Open(b, c.Keys)
}

// Download fetches the archive to the file dst and compares its checksum. After an
// error there is no file.
func (c *Client) Download(ctx context.Context, m Manifest, dst string, progress func(done, total int64)) (err error) {
	if err := m.Valid(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	res, err := c.get(ctx, "download/v"+m.Version+"/"+m.File)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() {
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			os.Remove(dst)
		}
	}()
	// A connection that stands still is given up, however long the whole takes.
	stall := time.AfterFunc(stallTime, cancel)
	defer stall.Stop()
	h, n, buf := sha256.New(), int64(0), make([]byte, 64<<10)
	for {
		k, rerr := res.Body.Read(buf)
		if k > 0 {
			stall.Reset(stallTime)
			if n += int64(k); n > m.Size {
				return errors.New("the download is larger than it should be")
			}
			h.Write(buf[:k])
			if _, err := f.Write(buf[:k]); err != nil {
				return err
			}
			if progress != nil {
				progress(n, m.Size)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fmt.Errorf("the download stopped after %d of %d KB: %w", n>>10, m.Size>>10, rerr)
		}
	}
	if n != m.Size || hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return errors.New("the download is damaged (wrong checksum)")
	}
	return f.Sync()
}

const stallTime = time.Minute
