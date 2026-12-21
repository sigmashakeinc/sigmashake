package auditkeys

import (
	"context"
	"errors"
	"fmt"

	"github.com/sigmashakeinc/ssg-go/internal/auditcrypt"
	"github.com/sigmashakeinc/ssg-go/internal/secretstore"
)

type kekAdapter struct {
	name string
	st   secretstore.Store
}

func (a *kekAdapter) Name() string { return a.name }

func item(account string) secretstore.Item {
	return secretstore.Item{Service: Service, Account: account}
}

func (a *kekAdapter) Get(ctx context.Context, account string) ([]byte, error) {
	v, err := bounded(ctx, func() ([]byte, error) { return a.st.Get(item(account)) })
	if err != nil {
		return nil, mapErr(err)
	}
	return v, nil
}

func (a *kekAdapter) Put(ctx context.Context, account string, secret []byte) error {
	cp := append([]byte(nil), secret...)
	_, err := bounded(ctx, func() (struct{}, error) {
		defer func() {
			for i := range cp {
				cp[i] = 0
			}
		}()
		return struct{}{}, a.st.Put(item(account), cp)
	})
	return mapErr(err)
}

func (a *kekAdapter) Delete(ctx context.Context, account string) error {
	_, err := bounded(ctx, func() (struct{}, error) { return struct{}{}, a.st.Delete(item(account)) })
	return mapErr(err)
}

func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, auditcrypt.ErrKEKNotFound), errors.Is(err, auditcrypt.ErrKEKUnavailable):
		return err
	case errors.Is(err, secretstore.ErrNotFound):
		return auditcrypt.ErrKEKNotFound
	default:
		return fmt.Errorf("%w: %v", auditcrypt.ErrKEKUnavailable, err)
	}
}

func bounded[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	type result struct {
		v   T
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := fn()
		ch <- result{v, err}
	}()
	select {
	case r := <-ch:
		return r.v, r.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}
