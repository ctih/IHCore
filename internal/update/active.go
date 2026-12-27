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

// FirstName is the same for new installations: a controller fetches it only once.
const FirstName = "ihcore-first.txt"

// SourcesName is a file no controller fetches. Automatic programs that fetch every file of
// a release fetch this one too, which tells them from the controllers.
const SourcesName = "ihcore-sources.txt"

// Released says whether v is the number of a version that can be in a release.
func Released(v string) bool { return reVersion.MatchString(v) }

// Say fetches ActiveName or FirstName of the version that runs here.
func (c *Client) Say(ctx context.Context, version, name string) error {
	if !Released(version) {
		return ErrNone
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	res, err := c.get(ctx, c.base()+"/download/v"+version+"/"+name)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, err = io.Copy(io.Discard, io.LimitReader(res.Body, maxText))
	return err
}
