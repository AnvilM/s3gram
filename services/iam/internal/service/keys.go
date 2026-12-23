package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"project/iam/internal/platform/httpx"
	"project/iam/internal/repo"
)

const (
	idAlphabet     = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	secretAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	idPrefix       = "TGS"
	idRandomLength = 17
	secretLength   = 40
	maxNameLength  = 100
	maxScopeBucket = 100
	idAttempts     = 5
)

// The naming rules s3 applies when it creates a bucket.
var bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

const reservedBucket = "healthz"

func validBucketName(b string) bool {
	return bucketName.MatchString(b) && b != reservedBucket && net.ParseIP(b) == nil
}

// KeyView is an access key as the management routes show it. It never holds the secret.
type KeyView struct {
	ID         string
	Name       string
	Status     string
	Mode       string
	AllBuckets bool
	Buckets    []string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// CreateParams describe a new access key.
type CreateParams struct {
	Name       string
	Mode       string
	AllBuckets bool
	Buckets    []string
}

// PatchParams are the changes of an access key; a nil field is left as it is.
type PatchParams struct {
	Name       *string
	Status     *string
	Mode       *string
	AllBuckets *bool
	Buckets    *[]string
}

func view(k repo.Key) KeyView {
	b := k.Buckets
	if b == nil {
		b = []string{}
	}
	return KeyView{ID: k.ID, Name: k.Name, Status: k.Status, Mode: k.Mode, AllBuckets: k.AllBuckets,
		Buckets: b, CreatedAt: k.CreatedAt, UpdatedAt: k.UpdatedAt}
}

func randomString(alphabet string, n int) (string, error) {
	out := make([]byte, n)
	max := big.NewInt(int64(len(alphabet)))
	for i := range out {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("read random: %w", err)
		}
		out[i] = alphabet[v.Int64()]
	}
	return string(out), nil
}

// EnsureRootKey creates the root access key from the configuration when no key
// with its id exists. An existing key is never changed.
func (s *Service) EnsureRootKey(ctx context.Context) (created bool, err error) {
	sealed, err := s.box.Seal(s.opts.RootAccessKeyID, s.opts.RootSecretAccessKey)
	if err != nil {
		return false, err
	}
	return s.repo.InsertKeyIfAbsent(ctx, repo.Key{
		ID: s.opts.RootAccessKeyID, Name: "root", SecretEnc: sealed,
		Status: repo.StatusActive, Mode: repo.ModeReadWrite, AllBuckets: true,
	})
}

// validateName checks a key name and returns it without surrounding spaces.
func validateName(p *httpx.Problems, name string) string {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxNameLength {
		p.Addf("name", "must be 1 to %d characters", maxNameLength)
	} else if strings.ContainsFunc(name, unicode.IsControl) {
		p.Add("name", "must not contain control characters")
	}
	return name
}

func validateMode(p *httpx.Problems, mode string) {
	if mode != repo.ModeReadOnly && mode != repo.ModeReadWrite {
		p.Add("mode", "must be read-only or read-write")
	}
}

// normalizeScope checks a scope and returns its sorted, unique bucket list.
func normalizeScope(p *httpx.Problems, all bool, buckets []string) []string {
	if all {
		if len(buckets) > 0 {
			p.Add("buckets", "must be empty when all_buckets is true")
		}
		return []string{}
	}
	if len(buckets) == 0 || len(buckets) > maxScopeBucket {
		p.Addf("buckets", "must list 1 to %d buckets when all_buckets is false", maxScopeBucket)
		return nil
	}
	out := slices.Clone(buckets)
	slices.Sort(out)
	out = slices.Compact(out)
	for _, b := range out {
		if !validBucketName(b) {
			p.Addf("buckets", "%q is not a valid bucket name", b)
		}
	}
	return out
}

// CreateKey creates an access key with a generated id and secret. The secret is
// returned only here.
func (s *Service) CreateKey(ctx context.Context, in CreateParams) (KeyView, string, error) {
	var p httpx.Problems
	name := validateName(&p, in.Name)
	validateMode(&p, in.Mode)
	buckets := normalizeScope(&p, in.AllBuckets, in.Buckets)
	if err := p.Err(); err != nil {
		return KeyView{}, "", err
	}
	secret, err := randomString(secretAlphabet, secretLength)
	if err != nil {
		return KeyView{}, "", err
	}
	for range idAttempts {
		suffix, err := randomString(idAlphabet, idRandomLength)
		if err != nil {
			return KeyView{}, "", err
		}
		id := idPrefix + suffix
		sealed, err := s.box.Seal(id, secret)
		if err != nil {
			return KeyView{}, "", err
		}
		k := repo.Key{ID: id, Name: name, SecretEnc: sealed, Status: repo.StatusActive,
			Mode: in.Mode, AllBuckets: in.AllBuckets, Buckets: buckets}
		if err := s.repo.InsertKey(ctx, k); errors.Is(err, repo.ErrExists) {
			continue
		} else if err != nil {
			return KeyView{}, "", err
		}
		created, err := s.repo.GetKey(ctx, id)
		if err != nil {
			return KeyView{}, "", err
		}
		return view(created), secret, nil
	}
	return KeyView{}, "", errors.New("generate access key id: too many collisions")
}

// GetKey returns one access key.
func (s *Service) GetKey(ctx context.Context, id string) (KeyView, error) {
	k, err := s.repo.GetKey(ctx, id)
	if err != nil {
		return KeyView{}, mapNotFound(err)
	}
	return view(k), nil
}

// ListKeys returns every access key.
func (s *Service) ListKeys(ctx context.Context) ([]KeyView, error) {
	keys, err := s.repo.ListKeys(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]KeyView, len(keys))
	for i, k := range keys {
		out[i] = view(k)
	}
	return out, nil
}

// PatchKey changes the name, status, mode or scope of an access key.
func (s *Service) PatchKey(ctx context.Context, id string, in PatchParams) (KeyView, error) {
	cur, err := s.repo.GetKey(ctx, id)
	if err != nil {
		return KeyView{}, mapNotFound(err)
	}
	var p httpx.Problems
	u := repo.Update{}
	if in.Name != nil {
		name := validateName(&p, *in.Name)
		u.Name = &name
	}
	if in.Status != nil {
		if *in.Status != repo.StatusActive && *in.Status != repo.StatusDisabled {
			p.Add("status", "must be active or disabled")
		}
		u.Status = in.Status
	}
	if in.Mode != nil {
		validateMode(&p, *in.Mode)
		u.Mode = in.Mode
	}
	if in.AllBuckets != nil || in.Buckets != nil {
		all := cur.AllBuckets
		if in.AllBuckets != nil {
			all = *in.AllBuckets
		}
		buckets := cur.Buckets
		if in.Buckets != nil {
			buckets = *in.Buckets
		} else if all {
			buckets = nil
		}
		buckets = normalizeScope(&p, all, buckets)
		u.AllBuckets, u.Buckets = &all, &buckets
	}
	if err := p.Err(); err != nil {
		return KeyView{}, err
	}
	k, err := s.repo.UpdateKey(ctx, id, u)
	if err != nil {
		return KeyView{}, mapNotFound(err)
	}
	return view(k), nil
}

// DeleteKey removes an access key.
func (s *Service) DeleteKey(ctx context.Context, id string) error {
	return mapNotFound(s.repo.DeleteKey(ctx, id))
}

func mapNotFound(err error) error {
	if errors.Is(err, repo.ErrNotFound) {
		return httpx.NotFound("access key not found")
	}
	return err
}
