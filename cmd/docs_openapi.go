package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/transport"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"
)

const (
	openapiURL    = "https://www.c1.ai/api/openapi.yaml"
	cacheMaxAge   = 24 * time.Hour
	cacheDirName  = ".c1i"
	cacheFileName = "api-openapi.yaml"

	// maxOpenAPISpecBytes is several times the ~4 MB spec.
	maxOpenAPISpecBytes = 32 << 20
)

// openAPIBase is the spec fetch's innermost transport; tests stub it.
var openAPIBase http.RoundTripper

var docsOpenapiCmd = &cobra.Command{
	Use:   "openapi",
	Short: "Dump the raw C1 OpenAPI spec (no auth required)",
	RunE: func(cmd *cobra.Command, args []string) error {
		data, err := fetchOpenAPISpec(cmd)
		if err != nil {
			return err
		}
		_, err = cmd.OutOrStdout().Write(data)
		return wrapOutputErr(err)
	},
}

var docsEndpointsCmd = &cobra.Command{
	Use:   "endpoints [--filter <pattern>]",
	Short: "List all API endpoints, filterable by keyword (no auth required)",
	Long: `Search the public C1 OpenAPI spec for endpoints. Unlike semantic "docs
search", no output from --filter is a real no-match in that spec. It does not
prove no C1 operation exists. Use first-class commands to inspect tenant
resources. Pass a returned path to "docs endpoint" for its full schema.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		data, err := fetchOpenAPISpec(cmd)
		if err != nil {
			return err
		}

		filter, _ := cmd.Flags().GetString("filter")
		filter = strings.ToLower(filter)

		var spec struct {
			Paths map[string]map[string]any `yaml:"paths"`
		}
		if err := yaml.Unmarshal(data, &spec); err != nil {
			return fmt.Errorf("failed to parse OpenAPI spec: %w", err)
		}

		type endpoint struct {
			Method      string `json:"method"`
			Path        string `json:"path"`
			Summary     any    `json:"summary"`
			OperationID any    `json:"operation_id"`
		}

		var endpoints []endpoint
		for path, methods := range spec.Paths {
			for method, raw := range methods {
				if !slices.Contains(docsPathOperationKeys, method) {
					continue
				}
				op, _ := raw.(map[string]any)
				summary, _ := op["summary"].(string)
				operationID, _ := op["operationId"].(string)
				description, _ := op["description"].(string)
				e := endpoint{
					Method:      strings.ToUpper(method),
					Path:        path,
					Summary:     nilIfEmpty(summary),
					OperationID: nilIfEmpty(operationID),
				}
				if filter != "" {
					haystack := strings.ToLower(e.Path + " " + summary + " " + operationID + " " + description)
					if !strings.Contains(haystack, filter) {
						continue
					}
				}
				endpoints = append(endpoints, e)
			}
		}

		sort.Slice(endpoints, func(i, j int) bool {
			if endpoints[i].Path != endpoints[j].Path {
				return endpoints[i].Path < endpoints[j].Path
			}
			return endpoints[i].Method < endpoints[j].Method
		})

		enc := newEmitter(cmd)
		for _, e := range endpoints {
			if err := enc.Encode(e); err != nil {
				return err
			}
		}

		if len(endpoints) == 0 && filter != "" {
			notice(cmd, noticeInfo, fmt.Sprintf(
				"No endpoints matched %q in the public OpenAPI spec. Try 'c1i docs search %q' for related documentation, or a first-class command to inspect tenant resources.",
				filter, filter), nil)
		}

		return nil
	},
}

var docsEndpointHTTPMethods = []string{"get", "post", "put", "patch", "delete"}

// docsPathOperationKeys are every OpenAPI path-item key that holds an
// operation. docsEndpointHTTPMethods is the subset --method accepts; this
// wider list is what `docs endpoints` keeps and what filtering drops, so
// path-level metadata (parameters, summary, servers, x-*) survives.
var docsPathOperationKeys = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

var docsEndpointCmd = &cobra.Command{
	Use:   "endpoint <path>",
	Short: "Show full request/response schema for an API endpoint (no auth required)",
	Long: `Show the full request and response schema for a specific C1 API
endpoint. The path is one of the values returned by 'c1i docs endpoints'
(no auth required for either command). For a named component schema, use
'c1i docs schema <component-name>'.

--method get|post|put|patch|delete (case-insensitive) scopes the output to
one HTTP method instead of every method the path defines, keeping the path's
shared parameters and other path-level metadata. An unknown value exits 2 and
lists the accepted methods; a supported method the path doesn't define exits 2
and lists the methods the path does define.

Examples:
  c1i docs endpoint /api/v1/users/{id}
  c1i docs endpoint /api/v1/users/{id} --method get
  c1i docs endpoint /api/v1/search/tasks --method post
  c1i docs endpoint /api/v1/auth/introspect`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		spec, err := loadOpenAPISpec(cmd)
		if err != nil {
			return err
		}

		target := args[0]

		paths, ok := spec["paths"].(map[string]any)
		if !ok {
			return fmt.Errorf("no paths found in spec")
		}

		pathObj, ok := paths[target].(map[string]any)
		if !ok {
			return &usageError{fmt.Errorf("endpoint %s not found", target)}
		}

		// Resolve first: a path item may be just {"$ref": "..."}, and
		// resolveRefs expands every method, so the filtered output matches
		// the default output's selected method exactly.
		resolved, ok := resolveRefs(pathObj, spec, 0, nil).(map[string]any)
		if !ok {
			return fmt.Errorf("endpoint %s did not resolve to an object", target)
		}

		if method, _ := cmd.Flags().GetString("method"); method != "" {
			filtered, err := filterEndpointByMethod(target, resolved, method)
			if err != nil {
				return err
			}
			resolved = filtered
		}

		out, err := json.Marshal(resolved)
		if err != nil {
			return err
		}
		return writeObject(cmd, out)
	},
}

var docsSchemaCmd = &cobra.Command{
	Use:   "schema <component-name>",
	Short: "Show a component schema from the OpenAPI spec (no auth required)",
	Long: `Show one components/schemas object from the public C1 OpenAPI spec,
with local $refs expanded where the resolver reaches them; repeated refs may
remain pointers because of the cycle/depth guard. Use it when an endpoint's
request or response points at a named schema whose fields you need, such as
AutomationStep.

The name may be the bare component name (AutomationStep), a
components/schemas/ path, or a #/components/schemas/ pointer.

Examples:
  c1i docs schema AutomationStep
  c1i docs schema components/schemas/AutomationStep
  c1i docs schema AutomationStep --fields properties`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		spec, err := loadOpenAPISpec(cmd)
		if err != nil {
			return err
		}

		ref, candidates, ok := componentSchemaRef(spec, args[0])
		if !ok {
			if len(candidates) > 0 {
				return &usageError{fmt.Errorf("component schema %s is ambiguous; matches: %s", args[0], strings.Join(candidates, ", "))}
			}
			return &usageError{fmt.Errorf("component schema %s not found in the public OpenAPI spec", args[0])}
		}
		resolved := resolveRefs(map[string]any{"$ref": ref}, spec, 0, nil)
		out, err := json.Marshal(resolved)
		if err != nil {
			return err
		}
		return writeObject(cmd, out)
	},
}

// componentSchemaRef normalizes the accepted spellings to a local ref. The
// public spec keys most components by their fully-qualified message name (for
// example c1.api.automations.v1.AutomationStep); a bare name resolves to a
// unique dot-suffix first, otherwise a unique x-speakeasy-name-override.
// candidates is non-empty only when the name was ambiguous.
func componentSchemaRef(spec map[string]any, target string) (ref string, candidates []string, ok bool) {
	name := strings.TrimPrefix(target, "#/")
	name = strings.TrimPrefix(name, "components/schemas/")
	if name == "" || strings.Contains(name, "/") {
		return "", nil, false
	}
	components, ok := spec["components"].(map[string]any)
	if !ok {
		return "", nil, false
	}
	schemas, ok := components["schemas"].(map[string]any)
	if !ok {
		return "", nil, false
	}
	if _, ok := schemas[name]; ok {
		return "#/components/schemas/" + name, nil, true
	}
	keys := make([]string, 0, len(schemas))
	for key := range schemas {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var overrides, suffixes []string
	for _, key := range keys {
		if obj, ok := schemas[key].(map[string]any); ok {
			if override, _ := obj["x-speakeasy-name-override"].(string); override == name {
				overrides = append(overrides, key)
			}
		}
		if strings.HasSuffix(key, "."+name) {
			suffixes = append(suffixes, key)
		}
	}
	switch {
	case len(suffixes) == 1:
		return "#/components/schemas/" + suffixes[0], nil, true
	case len(overrides) == 1:
		return "#/components/schemas/" + overrides[0], nil, true
	case len(overrides) > 1:
		return "", overrides, false
	case len(suffixes) > 1:
		return "", suffixes, false
	default:
		return "", nil, false
	}
}

// filterEndpointByMethod narrows a resolved path item to the single named HTTP
// method, keeping its path-level metadata. method is matched case-insensitively
// against docsEndpointHTTPMethods; an unrecognized method, or one target
// doesn't define, is a usage error that lists the methods target actually
// defines, so the caller sees valid choices immediately instead of re-running
// without --method.
func filterEndpointByMethod(target string, pathObj map[string]any, method string) (map[string]any, error) {
	normalized := strings.ToLower(strings.TrimSpace(method))
	if !slices.Contains(docsEndpointHTTPMethods, normalized) {
		return nil, &usageError{fmt.Errorf("--method %q is not one of %s", method, strings.Join(docsEndpointHTTPMethods, ", "))}
	}

	if _, ok := pathObj[normalized]; !ok {
		defined := definedEndpointMethods(pathObj)
		if len(defined) == 0 {
			return nil, &usageError{fmt.Errorf("endpoint %s does not define any of %s", target, strings.Join(docsEndpointHTTPMethods, ", "))}
		}
		return nil, &usageError{fmt.Errorf("endpoint %s has no %s method; it defines: %s", target, strings.ToUpper(normalized), strings.Join(defined, ", "))}
	}

	filtered := make(map[string]any, len(pathObj))
	for key, value := range pathObj {
		if slices.Contains(docsPathOperationKeys, key) && key != normalized {
			continue
		}
		filtered[key] = value
	}
	return filtered, nil
}

// definedEndpointMethods lists the operations present in pathObj, sorted, so a
// path-level summary or $ref is never reported as an HTTP method.
func definedEndpointMethods(pathObj map[string]any) []string {
	defined := make([]string, 0, len(docsEndpointHTTPMethods))
	for _, m := range docsEndpointHTTPMethods {
		if _, ok := pathObj[m]; ok {
			defined = append(defined, strings.ToUpper(m))
		}
	}
	sort.Strings(defined)
	return defined
}

func init() {
	docsEndpointsCmd.Flags().String("filter", "", "Filter endpoints by pattern (matches path, summary, operation ID, description)")
	docsEndpointCmd.Flags().String("method", "", "Scope output to one HTTP method: get, post, put, patch, or delete (case-insensitive)")
	docsCmd.AddCommand(docsOpenapiCmd)
	docsCmd.AddCommand(docsEndpointsCmd)
	docsCmd.AddCommand(docsEndpointCmd)
	docsCmd.AddCommand(docsSchemaCmd)
}

func loadOpenAPISpec(cmd *cobra.Command) (map[string]any, error) {
	data, err := fetchOpenAPISpec(cmd)
	if err != nil {
		return nil, err
	}
	var spec map[string]any
	if err := yaml.Unmarshal(data, &spec); err != nil {
		return nil, fmt.Errorf("failed to parse OpenAPI spec: %w", err)
	}
	return spec, nil
}

func fetchOpenAPISpec(cmd *cobra.Command) ([]byte, error) {
	cachePath := openAPICachePath()

	if cachePath != "" {
		if info, err := os.Stat(cachePath); err == nil && time.Since(info.ModTime()) < cacheMaxAge {
			// An unreadable cache falls through to a fetch.
			if data, err := os.ReadFile(cachePath); err == nil { // #nosec G304 -- cachePath is a fixed internal path (openAPICachePath), not caller input
				return data, nil
			}
		}
	}

	req, err := http.NewRequestWithContext(cmd.Context(), http.MethodGet, openapiURL, nil)
	if err != nil {
		return nil, err
	}

	// Later options win, so the retry override follows the global ones.
	hc := transport.New(openAPIBase, append(globalTransportOptions(),
		transport.WithMaxRetries(openAPIRetries(cachePath)),
		transport.WithMaxResponseBytes(maxOpenAPISpecBytes),
	)...)
	resp, err := hc.Do(req)
	if err != nil {
		return staleOpenAPISpec(cmd, cachePath, externalServiceError(err, "fetching OpenAPI spec"))
	}
	if resp.StatusCode != http.StatusOK {
		apiErr := &client.APIError{Method: req.Method, Path: req.URL.EscapedPath(), StatusCode: resp.StatusCode}
		return staleOpenAPISpec(cmd, cachePath, externalServiceError(apiErr, "fetching OpenAPI spec"))
	}
	data := resp.Body
	// A captive portal answers 200 with HTML, and caching that would serve it
	// until cacheMaxAge.
	var doc map[string]any
	err = yaml.Unmarshal(data, &doc)
	if _, ok := doc["paths"]; err != nil || !ok {
		return staleOpenAPISpec(cmd, cachePath, externalServiceError(fmt.Errorf("%s did not return an OpenAPI document", openapiURL), "fetching OpenAPI spec"))
	}

	if cachePath != "" {
		writeOpenAPICache(cachePath, data)
	}
	return data, nil
}

// openAPIRetries is the configured retry count, except that a fetch with a
// cached spec to fall back on makes one attempt unless the user set
// --max-retries or C1I_MAX_RETRIES: retries would only delay the fallback.
func openAPIRetries(cachePath string) int {
	if info, err := os.Stat(cachePath); err == nil && info.Mode().IsRegular() &&
		os.Getenv("C1I_MAX_RETRIES") == "" && !rootCmd.PersistentFlags().Changed("max-retries") {
		return 0
	}
	return viper.GetInt("max_retries")
}

// staleOpenAPISpec returns the cached spec, however old, or err if there is
// none. It warns on stderr, leaving stdout clean for pipes.
func staleOpenAPISpec(cmd *cobra.Command, cachePath string, err error) ([]byte, error) {
	if cachePath == "" {
		return nil, err
	}
	info, statErr := os.Stat(cachePath)
	data, readErr := os.ReadFile(cachePath) // #nosec G304 -- cachePath is a fixed internal path (openAPICachePath), not caller input
	if statErr != nil || readErr != nil {
		return nil, err
	}
	notice(cmd, noticeInfo, fmt.Sprintf("Warning: using cached OpenAPI spec from %s ago (%v)",
		formatAge(time.Since(info.ModTime())), err), nil)
	return data, nil
}

func formatAge(d time.Duration) string {
	d = max(d, 0) // a future mtime (clock skew) reads as 0m, not negative
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	default:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
}

// writeOpenAPICache is best-effort. The rename keeps a reader from seeing a
// partial file. The temp name isn't in cacheFiles, so the prune after the
// rename sweeps one a crash left behind; a concurrent refresh's prune can also
// remove ours, which only skips this write.
func writeOpenAPICache(cachePath string, data []byte) {
	dir := filepath.Dir(cachePath)
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, "."+cacheFileName+".tmp-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	_, writeErr := tmp.Write(data)
	chmodErr := tmp.Chmod(0o644) // #nosec G302 -- cached OpenAPI spec is public C1 API documentation, not sensitive
	if closeErr := tmp.Close(); writeErr != nil || chmodErr != nil || closeErr != nil {
		return
	}
	if os.Rename(tmpName, cachePath) == nil {
		pruneCacheDir(dir)
	}
}

// openAPICachePath returns "" when there is no usable home dir, which disables
// the cache: a relative path would put it in the working directory.
func openAPICachePath() string {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Join(home, cacheDirName, "cache", cacheFileName)
}

const maxRefDepth = 10

// resolveRefs recursively resolves $ref pointers in the spec with cycle detection.
func resolveRefs(node any, root map[string]any, depth int, seen map[string]bool) any {
	if depth > maxRefDepth {
		return node
	}
	if seen == nil {
		seen = make(map[string]bool)
	}
	switch v := node.(type) {
	case map[string]any:
		if ref, ok := v["$ref"].(string); ok {
			if seen[ref] {
				return map[string]string{"$ref": ref}
			}
			seen[ref] = true
			resolved := followRef(ref, root)
			if resolved != nil {
				return resolveRefs(resolved, root, depth+1, seen)
			}
		}
		// seen is shared across siblings, so only the first to reach a ref
		// expands it; sorted keys make that the same sibling on every run.
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		out := make(map[string]any, len(v))
		for _, key := range keys {
			out[key] = resolveRefs(v[key], root, depth, seen)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, val := range v {
			out[i] = resolveRefs(val, root, depth, seen)
		}
		return out
	default:
		return node
	}
}

func followRef(ref string, root map[string]any) any {
	ref = strings.TrimPrefix(ref, "#/")
	parts := strings.Split(ref, "/")
	var current any = root
	for _, part := range parts {
		m, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current, ok = m[part]
		if !ok {
			return nil
		}
	}
	return current
}
