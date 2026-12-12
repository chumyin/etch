package shell

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
)

// SecretsModule stores small secrets in the OS credential store.
type SecretsModule struct {
	service string
}

// Secrets stores and retrieves secrets from the system credential store.
var Secrets SecretsModule

// ErrSecretNotFound is returned by Secrets.Get when no secret exists for the key.
var ErrSecretNotFound = driver.ErrSecretNotFound

// MaxSecretSize is the largest secret Secrets.Set stores, in bytes.
const MaxSecretSize = 2560

const maxSecretKeyLen = 256

// Service returns Secrets scoped to service in place of the app's identifier.
func (SecretsModule) Service(service string) SecretsModule { return SecretsModule{service: service} }

func (s SecretsModule) serviceName() (string, error) {
	if s.service == "" {
		return appID(), nil
	}
	return s.service, checkSecretName("service", s.service)
}

// Set stores value under key, replacing any previous value.
func (s SecretsModule) Set(key string, value []byte) error {
	service, err := s.check(key)
	if err != nil {
		return err
	}
	if len(value) > MaxSecretSize {
		return fmt.Errorf("etch: secret %q has %d bytes, more than MaxSecretSize (%d)", key, len(value), MaxSecretSize)
	}
	return offMain(func() error { return wrapSecretErr(host.Backend().Secrets().SetSecret(service, key, value)) })
}

// Get returns the secret stored under key, or ErrSecretNotFound.
func (s SecretsModule) Get(key string) ([]byte, error) {
	service, err := s.check(key)
	if err != nil {
		return nil, err
	}
	type result struct {
		v   []byte
		err error
	}
	r := offMain(func() result {
		v, err := host.Backend().Secrets().Secret(service, key)
		return result{v, wrapSecretErr(err)}
	})
	return r.v, r.err
}

// Delete removes the secret stored under key.
func (s SecretsModule) Delete(key string) error {
	service, err := s.check(key)
	if err != nil {
		return err
	}
	return offMain(func() error { return wrapSecretErr(host.Backend().Secrets().DeleteSecret(service, key)) })
}

func (s SecretsModule) check(key string) (string, error) {
	if err := checkSecretName("key", key); err != nil {
		return "", err
	}
	return s.serviceName()
}

func checkSecretName(what, name string) error {
	switch {
	case name == "":
		return fmt.Errorf("etch: empty secret %s", what)
	case len(name) > maxSecretKeyLen:
		return fmt.Errorf("etch: secret %s has %d bytes, more than %d", what, len(name), maxSecretKeyLen)
	case strings.ContainsRune(name, 0):
		return fmt.Errorf("etch: secret %s %q contains NUL", what, name)
	}
	return nil
}

func wrapSecretErr(err error) error {
	if err == nil || errors.Is(err, ErrSecretNotFound) {
		return err
	}
	return fmt.Errorf("etch: secrets: %w", err)
}

func offMain[T any](fn func() T) T {
	if host.IsMainThread == nil || !host.IsMainThread() || host.Initialized == nil || !host.Initialized() || (host.Stopped != nil && host.Stopped()) {
		return fn()
	}
	ch := make(chan T, 1)
	go func() { host.Deliver(ch, fn()) }()
	if v, ok := host.AwaitOK(ch); ok {
		return v
	}
	return <-ch
}
