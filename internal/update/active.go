package update

import (
	"context"
	"io"
	"time"
)

// ActiveName is a small file in every release. Each controller fetches the one of its
// own version once a day, and GitHub counts how often that happens: that is how the
// number of active controllers is known (cmd/activecount, docs/active.md). The file
// says what it is for. Nothing is sent but the request itself.
const ActiveName = "ihcore-active.txt"

// Released says whether v is the number of a version that can be in a release.
func Released(v string) bool { return reVersion.MatchString(v) }

// Active fetches the file of the version that runs here.
func (c *Client) Active(ctx context.Context, version string) error {
	if !Released(version) {
		return ErrNone
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	res, err := c.get(ctx, c.base()+"/download/v"+version+"/"+ActiveName)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, err = io.Copy(io.Discard, io.LimitReader(res.Body, maxText))
	return err
}
