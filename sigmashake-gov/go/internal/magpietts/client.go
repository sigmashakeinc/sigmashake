package magpietts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

type Request struct {
	Kind  string `json:"kind"`
	Voice string `json:"voice"`
	Text  string `json:"text"`
}

type Synthesizer interface {
	Synthesize(ctx context.Context, req Request) ([]byte, error)
}

type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

const DefaultFunctionID = "877104f7-e885-42b9-8de8-f6e4c6303969"

func refuseRedirect(*http.Request, []*http.Request) error {
	return errors.New("magpietts: redirect refused")
}

func newSharedTransport() *http.Transport {
	t, ok := http.DefaultTransport.(*http.Transport)
	if ok {
		t = t.Clone()
	} else {
		t = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	t.ForceAttemptHTTP2 = true
	t.MaxIdleConnsPerHost = 2
	t.IdleConnTimeout = 90 * time.Second
	return t
}

var (
	sharedTransport = newSharedTransport()
	sharedClient    = NewHTTPClient()
)

func orShared(d Doer) Doer {
	if d != nil {
		return d
	}
	return sharedClient
}

func NewHTTPClient() *http.Client {
	return &http.Client{Transport: sharedTransport, CheckRedirect: refuseRedirect}
}

func Prewarm(ctx context.Context, d Doer, target string) {
	hr, err := http.NewRequestWithContext(ctx, http.MethodHead, target, nil)
	if err != nil {
		return
	}
	resp, err := orShared(d).Do(hr)
	if err != nil || resp == nil || resp.Body == nil {
		return
	}
	_ = resp.Body.Close()
}

type Kind int

const (
	KindUpstream Kind = iota
	KindQuota
)

type Error struct {
	Kind        Kind
	RetryAfterS int
}

func (e *Error) Error() string {
	switch e.Kind {
	case KindQuota:
		return "magpietts: quota used up"
	default:
		return "magpietts: upstream error"
	}
}

func upstreamErr() error { return &Error{Kind: KindUpstream} }

func doErr(ctx context.Context) error {
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}
	return upstreamErr()
}

const DirectTarget = "https://grpc.nvcf.nvidia.com:443"

const directPath = "/nvidia.riva.tts.RivaSpeechSynthesis/Synthesize"

const directRetryS = 60

const (
	grpcOK                = "0"
	grpcResourceExhausted = "8"
)

type DirectClient struct {
	Doer       Doer
	Target     string
	Key        string
	FunctionID string
}

func (c DirectClient) doer() Doer { return orShared(c.Doer) }

func (c DirectClient) Synthesize(ctx context.Context, req Request) ([]byte, error) {
	hr, err := c.newRequest(ctx, req)
	if err != nil {
		return nil, err
	}
	resp, err := c.doer().Do(hr)
	if err != nil {
		return nil, doErr(ctx)
	}
	defer resp.Body.Close()
	pcm, err := readDirectReply(ctx, resp)
	if err != nil {
		return nil, err
	}
	wav, err := WrapWAV(pcm)
	if err != nil {
		return nil, upstreamErr()
	}
	return wav, nil
}

func (c DirectClient) newRequest(ctx context.Context, req Request) (*http.Request, error) {
	locale, ok := VoiceLocale(req.Voice)
	if !ok {
		return nil, upstreamErr()
	}
	msg := EncodeSynthesizeRequest(req.Text, LanguageCode(locale), req.Voice)
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Target+directPath, bytes.NewReader(frameMessage(msg)))
	if err != nil {
		return nil, upstreamErr()
	}
	hr.Header.Set("Content-Type", "application/grpc")
	hr.Header.Set("TE", "trailers")
	hr.Header.Set("Authorization", "Bearer "+c.Key)
	hr.Header.Set("Function-Id", c.FunctionID)
	return hr, nil
}

func readDirectReply(ctx context.Context, resp *http.Response) ([]byte, error) {
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, &Error{Kind: KindQuota, RetryAfterS: directRetryS}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, upstreamErr()
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxWAVBytes+1024))
	if err != nil {
		return nil, doErr(ctx)
	}
	if err := checkGRPCStatus(resp); err != nil {
		return nil, err
	}
	return decodeAudio(body)
}

func checkGRPCStatus(resp *http.Response) error {
	status := resp.Trailer.Get("Grpc-Status")
	if status == "" {
		status = resp.Header.Get("Grpc-Status")
	}
	switch status {
	case grpcOK:
		return nil
	case grpcResourceExhausted:
		return &Error{Kind: KindQuota, RetryAfterS: directRetryS}
	default:
		return upstreamErr()
	}
}

func decodeAudio(body []byte) ([]byte, error) {
	msgs, err := parseFrames(body, MaxWAVBytes+1024)
	if err != nil || len(msgs) == 0 {
		return nil, upstreamErr()
	}
	var pcm []byte
	for _, m := range msgs {
		audio, derr := DecodeSynthesizeResponse(m)
		if derr != nil {
			return nil, upstreamErr()
		}
		pcm = append(pcm, audio...)
	}
	return pcm, nil
}
