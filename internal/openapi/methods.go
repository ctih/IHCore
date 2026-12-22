package openapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// decodeArrayItems collects every <arrayItem> element (any namespace, any
// wrapper) from a SOAP response and decodes each into a T. The IHC array types
// (ArrayOfint, ArrayOfWSResourceValue, ArrayOfWSDatalineResource) all use
// "arrayItem" as the repeated element, nested under a per-operation wrapper
// element whose name varies — so scanning by local name is simpler and more
// robust than a fixed struct path.
func decodeArrayItems[T any](raw []byte) ([]T, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var out []T
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, err
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "arrayItem" {
			var item T
			if err := dec.DecodeElement(&item, &se); err != nil {
				return out, err
			}
			out = append(out, item)
		}
	}
	return out, nil
}

// ProjectInfo mirrors WSProjectInfo (getProjectInfo).
type ProjectInfo struct {
	VisualMajorVersion   int    `xml:"visualMajorVersion"`
	VisualMinorVersion   int    `xml:"visualMinorVersion"`
	ProjectMajorRevision int    `xml:"projectMajorRevision"`
	ProjectMinorRevision int    `xml:"projectMinorRevision"`
	ProjectNumber        string `xml:"projectNumber"`
	CustomerName         string `xml:"customerName"`
	InstallerName        string `xml:"installerName"`
}

// GetProjectInfo returns project metadata. No-arg method: empty body.
func (c *Client) GetProjectInfo(ctx context.Context) (*ProjectInfo, []byte, error) {
	status, raw, err := c.Call(ctx, "getProjectInfo", ``)
	if err != nil {
		return nil, raw, err
	}
	if status != http.StatusOK {
		return nil, raw, fmt.Errorf("HTTP %d", status)
	}
	var env struct {
		PI ProjectInfo `xml:"Body>getProjectInfo1"`
	}
	if err := xml.Unmarshal(raw, &env); err != nil {
		return nil, raw, err
	}
	return &env.PI, raw, nil
}

// DatalineResource mirrors WSDatalineResource.
type DatalineResource struct {
	DatalineNumber int `xml:"datalineNumber"`
	ResourceID     int `xml:"resourceID"`
}

func (c *Client) getDatalineIDs(ctx context.Context, action string) ([]DatalineResource, []byte, error) {
	status, raw, err := c.Call(ctx, action, ``)
	if err != nil {
		return nil, raw, err
	}
	if status != http.StatusOK {
		return nil, raw, fmt.Errorf("HTTP %d", status)
	}
	items, err := decodeArrayItems[DatalineResource](raw)
	return items, raw, err
}

// GetDatalineInputIDs lists wired input resources (dataline number + resource ID).
func (c *Client) GetDatalineInputIDs(ctx context.Context) ([]DatalineResource, []byte, error) {
	return c.getDatalineIDs(ctx, "getDatalineInputIDs")
}

// GetDatalineOutputIDs lists wired output resources.
func (c *Client) GetDatalineOutputIDs(ctx context.Context) ([]DatalineResource, []byte, error) {
	return c.getDatalineIDs(ctx, "getDatalineOutputIDs")
}

// ResourceValue is a decoded WSResourceValue (polymorphic by xsi:type).
type ResourceValue struct {
	XsiType  string   `xml:"http://www.w3.org/2001/XMLSchema-instance type,attr"`
	Bool     *bool    `xml:"value"`
	Int      *int     `xml:"integer"`
	Float    *float64 `xml:"floatingPointValue"`
	EnumID   *int     `xml:"enumValueID"`
	EnumName string   `xml:"enumName"`
}

// String renders the value compactly for logging.
func (v ResourceValue) String() string {
	t := v.XsiType
	if i := strings.IndexByte(t, ':'); i >= 0 {
		t = t[i+1:]
	}
	switch {
	case v.Bool != nil:
		return fmt.Sprintf("%s=%t", t, *v.Bool)
	case v.Int != nil:
		return fmt.Sprintf("%s=%d", t, *v.Int)
	case v.Float != nil:
		return fmt.Sprintf("%s=%g", t, *v.Float)
	case v.EnumID != nil:
		return fmt.Sprintf("%s=%d(%s)", t, *v.EnumID, v.EnumName)
	default:
		if t == "" {
			return "<empty>"
		}
		return t
	}
}

// GetValues reads current runtime values for the given resource IDs. The result
// is positional to ids. (getValues1 = ArrayOfint in, getValues2 =
// ArrayOfWSResourceValue out.)
func (c *Client) GetValues(ctx context.Context, ids []int) ([]ResourceValue, []byte, error) {
	var b strings.Builder
	b.WriteString(`<utcs:getValues1>`)
	for _, id := range ids {
		b.WriteString(`<utcs:arrayItem>`)
		b.WriteString(strconv.Itoa(id))
		b.WriteString(`</utcs:arrayItem>`)
	}
	b.WriteString(`</utcs:getValues1>`)

	status, raw, err := c.Call(ctx, "getValues", b.String())
	if err != nil {
		return nil, raw, err
	}
	if status != http.StatusOK {
		return nil, raw, fmt.Errorf("HTTP %d", status)
	}
	items, err := decodeArrayItems[ResourceValue](raw)
	return items, raw, err
}

// EnableSubscription registers interest in value changes for the given resource
// IDs, so a subsequent WaitForEvents long-poll returns their changes.
func (c *Client) EnableSubscription(ctx context.Context, ids []int) error {
	var b strings.Builder
	b.WriteString(`<utcs:enableSubscription1>`)
	for _, id := range ids {
		b.WriteString(`<utcs:arrayItem>`)
		b.WriteString(strconv.Itoa(id))
		b.WriteString(`</utcs:arrayItem>`)
	}
	b.WriteString(`</utcs:enableSubscription1>`)
	status, _, err := c.Call(ctx, "enableSubscription", b.String())
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("HTTP %d", status)
	}
	return nil
}

// ResourceEvent is one WSResourceValueEvent (a subscribed resource changed).
type ResourceEvent struct {
	ResourceID int           `xml:"m_resourceID"`
	Value      ResourceValue `xml:"m_value"`
}

// WaitForEvents long-polls for subscribed value changes, blocking server-side
// up to timeoutSec. Returns the changed events (may be empty on timeout) and
// whether the controller's logic engine is running. The caller's context
// deadline should exceed timeoutSec.
func (c *Client) WaitForEvents(ctx context.Context, timeoutSec int) ([]ResourceEvent, bool, error) {
	body := `<utcs:waitForEvents1>` + strconv.Itoa(timeoutSec) + `</utcs:waitForEvents1>`
	status, raw, err := c.Call(ctx, "waitForEvents", body)
	if err != nil {
		return nil, false, err
	}
	if status != http.StatusOK {
		return nil, false, fmt.Errorf("HTTP %d", status)
	}
	events, err := decodeArrayItems[ResourceEvent](raw)
	running := bytesContain(raw, "controllerExecutionRunning", "true")
	return events, running, err
}

// SetBoolean sets a boolean resource (an output/relay) to val via setValues.
func (c *Client) SetBoolean(ctx context.Context, id int, val bool) (bool, error) {
	body := `<utcs:setValues1><utcs:arrayItem>` +
		`<utcs:m_resourceID>` + strconv.Itoa(id) + `</utcs:m_resourceID>` +
		`<utcs:m_value xsi:type="utcsv:WSBooleanValue">` +
		`<utcsv:value>` + strconv.FormatBool(val) + `</utcsv:value>` +
		`</utcs:m_value></utcs:arrayItem></utcs:setValues1>`
	status, raw, err := c.Call(ctx, "setValues", body)
	if err != nil {
		return false, err
	}
	if status != http.StatusOK {
		return false, fmt.Errorf("HTTP %d", status)
	}
	m := reBool.FindSubmatch(raw)
	return m != nil && (string(m[1]) == "true" || string(m[1]) == "1"), nil
}

// intNoArg calls a no-argument method that returns a single int.
func (c *Client) intNoArg(ctx context.Context, action string) (int, error) {
	status, raw, err := c.Call(ctx, action, ``)
	if err != nil {
		return 0, err
	}
	if status != http.StatusOK {
		return 0, fmt.Errorf("HTTP %d", status)
	}
	m := reInt.FindSubmatch(raw)
	if m == nil {
		return 0, fmt.Errorf("no int in %s response", action)
	}
	v, _ := strconv.Atoi(string(m[1]))
	return v, nil
}

// GetProjectNumberOfSegments returns how many segments the project download has.
func (c *Client) GetProjectNumberOfSegments(ctx context.Context) (int, error) {
	return c.intNoArg(ctx, "getIHCProjectNumberOfSegments")
}

// GetProjectSegmentationSize returns the segment chunk size in bytes.
func (c *Client) GetProjectSegmentationSize(ctx context.Context) (int, error) {
	return c.intNoArg(ctx, "getIHCProjectSegmentationSize")
}

// GetProjectSegment downloads one project segment (0-based index). major/minor
// MUST equal the project's projectMajorRevision/projectMinorRevision from
// GetProjectInfo — the server returns an empty (xsi:nil) WSFile if they do not
// match. Returns the decoded bytes of this segment and the server filename.
func (c *Client) GetProjectSegment(ctx context.Context, index, major, minor int) ([]byte, string, error) {
	body := fmt.Sprintf(
		`<utcs:getIHCProjectSegment1>%d</utcs:getIHCProjectSegment1>`+
			`<utcs:getIHCProjectSegment2>%d</utcs:getIHCProjectSegment2>`+
			`<utcs:getIHCProjectSegment3>%d</utcs:getIHCProjectSegment3>`,
		index, major, minor)
	status, raw, err := c.Call(ctx, "getIHCProjectSegment", body)
	if err != nil {
		return nil, "", err
	}
	if status != http.StatusOK {
		return nil, "", fmt.Errorf("HTTP %d", status)
	}
	var env struct {
		Data     string `xml:"Body>getIHCProjectSegment4>data"`
		Filename string `xml:"Body>getIHCProjectSegment4>filename"`
	}
	if err := xml.Unmarshal(raw, &env); err != nil {
		return nil, "", err
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.Data))
	return data, env.Filename, err
}

// GetProjectSegmentRaw returns the raw SOAP response for one segment, for
// debugging the WSFile element/field names.
func (c *Client) GetProjectSegmentRaw(ctx context.Context, index, major, minor int) (int, []byte, error) {
	body := fmt.Sprintf(
		`<utcs:getIHCProjectSegment1>%d</utcs:getIHCProjectSegment1>`+
			`<utcs:getIHCProjectSegment2>%d</utcs:getIHCProjectSegment2>`+
			`<utcs:getIHCProjectSegment3>%d</utcs:getIHCProjectSegment3>`,
		index, major, minor)
	return c.Call(ctx, "getIHCProjectSegment", body)
}

// DownloadProject fetches the whole project by concatenating all segments.
// Returns the raw bytes (as served — typically gzip, i.e. ihcproject.gz) and
// the filename.
func (c *Client) DownloadProject(ctx context.Context) ([]byte, string, error) {
	pi, _, err := c.GetProjectInfo(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("getProjectInfo: %w", err)
	}
	n, err := c.GetProjectNumberOfSegments(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("numberOfSegments: %w", err)
	}
	var buf bytes.Buffer
	var filename string
	for i := 0; i < n; i++ {
		data, fn, err := c.GetProjectSegment(ctx, i, pi.ProjectMajorRevision, pi.ProjectMinorRevision)
		if err != nil {
			return nil, "", fmt.Errorf("segment %d/%d: %w", i, n, err)
		}
		if fn != "" {
			filename = fn
		}
		buf.Write(data)
	}
	return buf.Bytes(), filename, nil
}

// bytesContain reports whether a and b both appear in raw with a before b
// (cheap heuristic for an element=value pair in a known-shaped response).
func bytesContain(raw []byte, a, b string) bool {
	s := string(raw)
	i := strings.Index(s, a)
	if i < 0 {
		return false
	}
	return strings.Contains(s[i:], b)
}
