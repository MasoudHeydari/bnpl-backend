package main

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// Evaluate the actual ordered route/JWT matchers used by the rendered
// configurations. This tests static configuration, not Envoy runtime behavior.
type bnplStringMatch struct {
	Exact     *string    `yaml:"exact"`
	Prefix    *string    `yaml:"prefix"`
	SafeRegex *bnplRegex `yaml:"safe_regex"`
}
type bnplRegex struct {
	Regex string `yaml:"regex"`
}
type bnplHeaderMatch struct {
	Name         string           `yaml:"name"`
	StringMatch  *bnplStringMatch `yaml:"string_match"`
	PresentMatch *bool            `yaml:"present_match"`
}
type bnplRouteMatch struct {
	Path                *string           `yaml:"path"`
	Prefix              *string           `yaml:"prefix"`
	PathSeparatedPrefix *string           `yaml:"path_separated_prefix"`
	SafeRegex           *bnplRegex        `yaml:"safe_regex"`
	Headers             []bnplHeaderMatch `yaml:"headers"`
}

func (m bnplRouteMatch) matches(method, path, host string) bool {
	if m.Path != nil && path != *m.Path {
		return false
	}
	if m.Prefix != nil && !strings.HasPrefix(path, *m.Prefix) {
		return false
	}
	if m.PathSeparatedPrefix != nil && path != *m.PathSeparatedPrefix && !strings.HasPrefix(path, *m.PathSeparatedPrefix+"/") {
		return false
	}
	if m.SafeRegex != nil && !fullRegex(m.SafeRegex.Regex, path) {
		return false
	}
	for _, h := range m.Headers {
		value, present := map[string]string{":method": method, ":authority": host}[h.Name]
		if h.PresentMatch != nil && present != *h.PresentMatch {
			return false
		}
		if h.StringMatch != nil && (!present || !h.StringMatch.matches(value)) {
			return false
		}
	}
	return m.Path != nil || m.Prefix != nil || m.PathSeparatedPrefix != nil || m.SafeRegex != nil
}
func (m bnplStringMatch) matches(value string) bool {
	switch {
	case m.Exact != nil:
		return value == *m.Exact
	case m.Prefix != nil:
		return strings.HasPrefix(value, *m.Prefix)
	case m.SafeRegex != nil:
		return fullRegex(m.SafeRegex.Regex, value)
	default:
		return false
	}
}
func fullRegex(expr, value string) bool {
	return regexp.MustCompile("^(?:" + expr + ")$").MatchString(value)
}

type bnplMatchedRoute struct {
	Match bnplRouteMatch `yaml:"match"`
	Route struct {
		Cluster       string         `yaml:"cluster"`
		PrefixRewrite string         `yaml:"prefix_rewrite"`
		RetryPolicy   map[string]any `yaml:"retry_policy"`
	} `yaml:"route"`
	DirectResponse struct {
		Status int `yaml:"status"`
	} `yaml:"direct_response"`
	Requires struct {
		ProviderName string         `yaml:"provider_name"`
		Anonymous    map[string]any `yaml:"allow_missing_or_failed"`
	} `yaml:"requires"`
}

func firstBNPLMatch(t *testing.T, rules *yaml.Node, method, path, host string) bnplMatchedRoute {
	t.Helper()
	var ordered []bnplMatchedRoute
	require.NoError(t, rules.Decode(&ordered))
	for _, r := range ordered {
		if r.Match.matches(method, path, host) {
			return r
		}
	}
	return bnplMatchedRoute{}
}
func TestBNPLDocumentedOperationsMatchGatewayPolicy(t *testing.T) {
	raw, err := os.ReadFile("../../../../gen/swagger/swagger.json")
	require.NoError(t, err)
	var spec struct {
		Paths map[string]map[string]struct {
			Security []map[string][]string `json:"security"`
		} `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(raw, &spec))
	parameters := regexp.MustCompile(`\{[^}]+\}`)
	for _, env := range []string{"local", "hamravesh"} {
		t.Run(env, func(t *testing.T) {
			hcm := httpManager(byName(field(renderedStatic(t, env), "listeners"), "https_listener"))
			hosts := pick(hcm, "route_config", "virtual_hosts")
			platform := field(byName(hosts, "platform_services"), "routes")
			short := field(byName(hosts, "bnpl_short_links"), "routes")
			jwt := pick(byName(field(hcm, "http_filters"), "envoy.filters.http.jwt_authn"), "typed_config", "rules")
			apiHost, shortHost := "api.bnpl.test:8443", "dpay.ir:8443"
			if env == "hamravesh" {
				apiHost, shortHost = "api.dev.dlend.ir", "dev.dlend.ir"
			}
			domains := field(byName(hosts, "bnpl_short_links"), "domains")
			var names []string
			require.NoError(t, domains.Decode(&names))
			require.Contains(t, names, shortHost, "short-link host must match deployed BNPL SHORT_LINK_PUBLIC_HOST")
			require.NotContains(t, names, apiHost)
			if env == "hamravesh" {
				legacy := firstBNPLMatch(t, short, "GET", "/s/opaque", "s.dev.dlend.ir")
				require.Equal(t, 404, legacy.DirectResponse.Status)
			}
			total := 0
			for template, methods := range spec.Paths {
				for verb, op := range methods {
					method := strings.ToUpper(verb)
					switch method {
					case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
					default:
						continue
					}
					total++
					path := parameters.ReplaceAllString(template, "safe-audit-id")
					routes, host := platform, apiHost
					if strings.HasPrefix(template, "/s/") {
						routes, host = short, shortHost
					}
					route := firstBNPLMatch(t, routes, method, path, host)
					require.Equal(t, "bnpl_backend", route.Route.Cluster, "%s %s", method, template)
					require.Empty(t, route.Route.PrefixRewrite, "%s %s must preserve application path", method, template)
					policy := firstBNPLMatch(t, jwt, method, path, host)
					protected := false
					for _, security := range op.Security {
						if _, ok := security["PermissionAuth"]; ok {
							protected = true
						}
					}
					if protected {
						require.Equal(t, "identity_access_token", policy.Requires.ProviderName, "%s %s", method, template)
					} else {
						require.NotNil(t, policy.Requires.Anonymous, "%s %s", method, template)
					}
					if method != "GET" && method != "HEAD" {
						require.Empty(t, route.Route.RetryPolicy, "%s %s has a retry policy", method, template)
					}
				}
			}
			require.Positive(t, total)
			swagger := firstBNPLMatch(t, platform, "GET", "/bnpl/swagger/index.html", apiHost)
			require.Equal(t, "bnpl_backend", swagger.Route.Cluster)
			require.Equal(t, "/swagger", swagger.Route.PrefixRewrite)
			for _, probe := range []struct{ method, path string }{
				{"GET", "/s/opaque"}, {"POST", "/api/v1/admin/business-partners/id/memberships/id/unknown"}, {"DELETE", "/api/v1/admin/contracts/id/merchant-commission"},
				{"GET", "/api/v1/admin/credits/internal"}, {"GET", "/api/v1/admin/credits/allocation/internal"},
				{"POST", "/api/v1/admin/financing-plans/id/internal"}, {"GET", "/api/v1/admin/merchant/onboarding/acceptance-points/bind"},
				{"POST", "/api/v1/business-partners/id/obligations"}, {"GET", "/api/v1/internal/checkout-sessions"},
				{"PATCH", "/api/v1/admin/merchant/acceptance-points/id/lifecycle"},
				{"POST", "/api/v1/admin/merchant/financing-eligibilities/id/financing-plans/id/approve"},
				{"POST", "/api/v1/admin/merchant/purchase-channel-eligibilities/id/channels/pos/approve"},
				{"GET", "/api/v1/admin/merchants/id/financing-plans/id/eligibility/approve"},
				{"POST", "/api/v1/admin/merchants/id/purchase-channels/pos/eligibility/unknown"},
				{"POST", "/api/v1/admin/merchant/onboarding/applications/id/reviews"},
				{"GET", "/api/v1/admin/merchant/onboarding/applications/id/review"},
				{"PUT", "/api/v1/admin/merchant/onboarding/applications/id/review"},
				{"POST", "/control/otp"}, {"POST", "/control/payments/id"},
				{"GET", "/control/payments/id"}, {"GET", "/fake-payment/id"}, {"GET", "/simulator.js"},
			} {
				route := firstBNPLMatch(t, platform, probe.method, probe.path, apiHost)
				require.Empty(t, route.Route.Cluster, "%s %s unexpectedly exposed", probe.method, probe.path)
			}
			for _, probe := range []struct{ method, path string }{{"GET", "/opaque"}, {"POST", "/s/opaque"}, {"GET", "/s/opaque/extra"}, {"GET", "/api/v1/contracts"}, {"GET", "/healthz/live"}} {
				route := firstBNPLMatch(t, short, probe.method, probe.path, shortHost)
				require.Empty(t, route.Route.Cluster, "short-link host cannot expose %s %s", probe.method, probe.path)
			}
		})
	}
}
