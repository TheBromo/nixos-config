// Package gcp is the cloud adapter: Compute and Resource Manager REST reads
// for typed facts (identity, policy, quota, host keys), OpenTofu for every
// resource scratch owns, and gcloud for operator credentials and OS Login.
package gcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/thebromo/nixos-config/scratch/internal/run"
)

const (
	computeAPI = "https://compute.googleapis.com/compute/v1"
	crmAPI     = "https://cloudresourcemanager.googleapis.com/v1"
)

// ErrNotFound is a 404 from a Google API.
var ErrNotFound = errors.New("not found")

// APIError is any other non-2xx answer.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("google api: %d: %s", e.Status, e.Message) }

// Tokens hands out the operator's gcloud access token, fetched once per
// process. It is only ever passed in memory or through a child environment.
type Tokens struct {
	Runner run.Runner
	Gcloud string

	once  sync.Once
	token string
	err   error
}

// ErrNoCredentials means gcloud has no usable login.
var ErrNoCredentials = errors.New("gcloud has no valid credentials; run `gcloud auth login` and retry")

// Token returns a short-lived OAuth access token.
func (t *Tokens) Token(ctx context.Context) (string, error) {
	t.once.Do(func() {
		out, err := t.Runner.Run(ctx, run.Command{Name: t.Gcloud, Args: []string{"auth", "print-access-token", "--quiet"}, Quiet: true})
		if err != nil {
			t.err = fmt.Errorf("%w (%w)", ErrNoCredentials, err)
			return
		}
		t.token = string(bytes.TrimSpace(out))
		if t.token == "" {
			t.err = ErrNoCredentials
		}
	})
	return t.token, t.err
}

type api struct {
	http   *http.Client
	tokens *Tokens
	// quotaProject is billed for the requests (X-Goog-User-Project). Without
	// it they count against gcloud's shared OAuth client, whose quota other
	// gcloud users exhaust.
	quotaProject string
	// sleep waits between retries.
	sleep func(ctx context.Context, d time.Duration) error
}

// attempts of a request answered 429 or 5xx, with doubling waits.
const (
	attempts     = 5
	firstBackoff = 2 * time.Second
)

func (a api) do(ctx context.Context, method, rawURL string, body, out any) error {
	backoff := firstBackoff
	for i := 1; ; i++ {
		err := a.once(ctx, method, rawURL, body, out)
		var apiErr *APIError
		if i == attempts || !errors.As(err, &apiErr) || (apiErr.Status != http.StatusTooManyRequests && apiErr.Status < 500) {
			return err
		}
		if err := a.sleep(ctx, backoff); err != nil {
			return err
		}
		backoff *= 2
	}
}

func (a api) once(ctx context.Context, method, rawURL string, body, out any) error {
	token, err := a.tokens.Token(ctx)
	if err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding request: %w", err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
	if err != nil {
		return fmt.Errorf("building request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if a.quotaProject != "" {
		req.Header.Set("X-Goog-User-Project", a.quotaProject)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, redact(rawURL), err)
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("reading %s: %w", redact(rawURL), err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%s: %w", redact(rawURL), ErrNotFound)
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(data, &e) //nolint:errcheck // falls back to the status code
		return &APIError{Status: resp.StatusCode, Message: e.Error.Message}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decoding %s: %w", redact(rawURL), err)
	}
	return nil
}

func redact(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "request"
	}
	u.RawQuery = ""
	return u.String()
}

type instanceResource struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Zone        string            `json:"zone"`
	Status      string            `json:"status"`
	Labels      map[string]string `json:"labels"`
	SelfLink    string            `json:"selfLink"`
	MachineType string            `json:"machineType"`
	Disks       []struct {
		Source string `json:"source"`
		Boot   bool   `json:"boot"`
	} `json:"disks"`
	Metadata struct {
		Items []metadataItem `json:"items"`
	} `json:"metadata"`
}

type metadataItem struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func (a api) instance(ctx context.Context, project, zone, name string) (instanceResource, error) {
	var r instanceResource
	err := a.do(ctx, http.MethodGet, fmt.Sprintf("%s/projects/%s/zones/%s/instances/%s", computeAPI, project, zone, name), nil, &r)
	return r, err
}

func (a api) disk(ctx context.Context, project, zone, name string) error {
	return a.do(ctx, http.MethodGet, fmt.Sprintf("%s/projects/%s/zones/%s/disks/%s", computeAPI, project, zone, name), nil, nil)
}

type guestAttributes struct {
	QueryValue struct {
		Items []struct {
			Namespace string `json:"namespace"`
			Key       string `json:"key"`
			Value     string `json:"value"`
		} `json:"items"`
	} `json:"queryValue"`
}

func (a api) hostKeys(ctx context.Context, project, zone, name string) ([]string, error) {
	var r guestAttributes
	err := a.do(ctx, http.MethodGet, fmt.Sprintf("%s/projects/%s/zones/%s/instances/%s/getGuestAttributes?queryPath=hostkeys%%2F", computeAPI, project, zone, name), nil, &r)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, item := range r.QueryValue.Items {
		if item.Namespace == "hostkeys" {
			keys = append(keys, item.Key+" "+item.Value)
		}
	}
	return keys, nil
}

func (a api) imageFromFamily(ctx context.Context, project, family string) (string, error) {
	var r struct {
		SelfLink string `json:"selfLink"`
	}
	err := a.do(ctx, http.MethodGet, fmt.Sprintf("%s/projects/%s/global/images/family/%s", computeAPI, project, family), nil, &r)
	return r.SelfLink, err
}

func (a api) machineCPUs(ctx context.Context, project, zone, machineType string) (int, error) {
	var r struct {
		GuestCpus int `json:"guestCpus"`
	}
	err := a.do(ctx, http.MethodGet, fmt.Sprintf("%s/projects/%s/zones/%s/machineTypes/%s", computeAPI, project, zone, machineType), nil, &r)
	return r.GuestCpus, err
}

type quota struct {
	Metric string  `json:"metric"`
	Limit  float64 `json:"limit"`
	Usage  float64 `json:"usage"`
}

func (a api) regionQuotas(ctx context.Context, project, region string) ([]quota, error) {
	var r struct {
		Quotas []quota `json:"quotas"`
	}
	err := a.do(ctx, http.MethodGet, fmt.Sprintf("%s/projects/%s/regions/%s", computeAPI, project, region), nil, &r)
	return r.Quotas, err
}

type projectResource struct {
	CommonInstanceMetadata struct {
		Items []metadataItem `json:"items"`
	} `json:"commonInstanceMetadata"`
}

func (a api) project(ctx context.Context, project string) (projectResource, error) {
	var r projectResource
	err := a.do(ctx, http.MethodGet, fmt.Sprintf("%s/projects/%s", computeAPI, project), nil, &r)
	return r, err
}

func (a api) booleanPolicyEnforced(ctx context.Context, project, constraint string) (bool, error) {
	var r struct {
		BooleanPolicy struct {
			Enforced bool `json:"enforced"`
		} `json:"booleanPolicy"`
	}
	err := a.do(ctx, http.MethodPost, fmt.Sprintf("%s/projects/%s:getEffectiveOrgPolicy", crmAPI, project), map[string]string{"constraint": constraint}, &r)
	return r.BooleanPolicy.Enforced, err
}

func (a api) missingPermissions(ctx context.Context, project string, wanted []string) ([]string, error) {
	var r struct {
		Permissions []string `json:"permissions"`
	}
	if err := a.do(ctx, http.MethodPost, fmt.Sprintf("%s/projects/%s:testIamPermissions", crmAPI, project), map[string][]string{"permissions": wanted}, &r); err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, p := range r.Permissions {
		have[p] = true
	}
	var missing []string
	for _, p := range wanted {
		if !have[p] {
			missing = append(missing, p)
		}
	}
	return missing, nil
}

func (a api) listOwned(ctx context.Context, project, label string) ([]instanceResource, error) {
	var out []instanceResource
	next := ""
	for {
		q := url.Values{"filter": {"labels." + label + ":*"}}
		if next != "" {
			q.Set("pageToken", next)
		}
		var r struct {
			Items map[string]struct {
				Instances []instanceResource `json:"instances"`
			} `json:"items"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := a.do(ctx, http.MethodGet, fmt.Sprintf("%s/projects/%s/aggregated/instances?%s", computeAPI, project, q.Encode()), nil, &r); err != nil {
			return nil, err
		}
		for _, scope := range r.Items {
			out = append(out, scope.Instances...)
		}
		if r.NextPageToken == "" {
			return out, nil
		}
		next = r.NextPageToken
	}
}

// described is the part of a network or firewall scratch checks ownership by.
type described struct {
	Description string `json:"description"`
}

func (a api) network(ctx context.Context, project, name string) (described, error) {
	var r described
	err := a.do(ctx, http.MethodGet, fmt.Sprintf("%s/projects/%s/global/networks/%s", computeAPI, project, name), nil, &r)
	return r, err
}

func (a api) firewall(ctx context.Context, project, name string) (described, error) {
	var r described
	err := a.do(ctx, http.MethodGet, fmt.Sprintf("%s/projects/%s/global/firewalls/%s", computeAPI, project, name), nil, &r)
	return r, err
}

type subnetworkResource struct {
	Name        string `json:"name"`
	Network     string `json:"network"`
	Region      string `json:"region"`
	IPCidrRange string `json:"ipCidrRange"`
}

// subnetworks lists the subnetworks of the network in every region.
func (a api) subnetworks(ctx context.Context, project, network string) ([]subnetworkResource, error) {
	var out []subnetworkResource
	next := ""
	for {
		// The API stores the network as a www.googleapis.com URL, so match its
		// path only.
		q := url.Values{"filter": {fmt.Sprintf(`network eq .*/projects/%s/global/networks/%s`, project, network)}}
		if next != "" {
			q.Set("pageToken", next)
		}
		var r struct {
			Items map[string]struct {
				Subnetworks []subnetworkResource `json:"subnetworks"`
			} `json:"items"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := a.do(ctx, http.MethodGet, fmt.Sprintf("%s/projects/%s/aggregated/subnetworks?%s", computeAPI, project, q.Encode()), nil, &r); err != nil {
			return nil, err
		}
		suffix := fmt.Sprintf("/projects/%s/global/networks/%s", project, network)
		for _, scope := range r.Items {
			for _, sub := range scope.Subnetworks {
				if strings.HasSuffix(sub.Network, suffix) {
					out = append(out, sub)
				}
			}
		}
		if r.NextPageToken == "" {
			return out, nil
		}
		next = r.NextPageToken
	}
}
