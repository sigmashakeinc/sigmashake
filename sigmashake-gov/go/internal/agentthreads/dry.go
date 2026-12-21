package agentthreads

import (
	"context"
	"fmt"
	"hash/fnv"
	"sync/atomic"
)

func hashOf(s string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return fmt.Sprintf("%016x", h.Sum64())
}

type dryAPI struct {
	logf func(string, ...any)
	n    atomic.Int64
}

func (d *dryAPI) id(prefix string) string { return fmt.Sprintf("%s%d", prefix, d.n.Add(1)) }

func (d *dryAPI) GetChannel(context.Context, string) (Channel, error) {
	return Channel{ID: "dry-run", Type: ChannelText}, nil
}

func (d *dryAPI) GuildChannels(context.Context, string) ([]Channel, error) { return nil, nil }

func (d *dryAPI) EveryoneRole(context.Context, string) (Perm, error) { return 0, nil }

func (d *dryAPI) CreateTextThread(_ context.Context, _, name string) (string, error) {
	d.logf("dry-run: would create thread %q", name)
	return d.id("dry-thread-"), nil
}

func (d *dryAPI) CreateForumPost(_ context.Context, _, name, content string, tags []string) (string, string, error) {
	d.logf("dry-run: would create forum post %q tags=%v\n%s", name, tags, content)
	return d.id("dry-thread-"), d.id("dry-msg-"), nil
}

func (d *dryAPI) PostMessage(_ context.Context, thread, content string) (string, error) {
	d.logf("dry-run: would post to %s:\n%s", thread, content)
	return d.id("dry-msg-"), nil
}

func (d *dryAPI) EditMessage(_ context.Context, thread, msg, content string) error {
	d.logf("dry-run: would edit %s/%s:\n%s", thread, msg, content)
	return nil
}

func (d *dryAPI) PinMessage(_ context.Context, thread, msg string) error {
	d.logf("dry-run: would pin %s/%s", thread, msg)
	return nil
}

func (d *dryAPI) Archive(_ context.Context, thread string) error {
	d.logf("dry-run: would archive %s", thread)
	return nil
}

func (d *dryAPI) Unarchive(_ context.Context, thread string) error {
	d.logf("dry-run: would unarchive %s", thread)
	return nil
}

func (d *dryAPI) RenameThread(_ context.Context, thread, name string) error {
	d.logf("dry-run: would rename %s to %q", thread, name)
	return nil
}
