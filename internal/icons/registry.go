package icons

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// DefaultIconKey is the fallback icon key used when a requested icon key is not registered.
const DefaultIconKey = "family_compute"

//go:embed assets/icons.yaml
var embeddedIconsYAML []byte

type iconsFile struct {
	SchemaVersion string              `yaml:"schema_version"`
	Icons         map[string]iconSpec `yaml:"icons"`
}

type iconSpec struct {
	SVG string `yaml:"svg"`
}

// Registry holds validated inline SVGs and their precomputed base64 data URIs.
type Registry struct {
	svgs     map[string]string
	dataURIs map[string]string
	keys     []string
}

var (
	defaultRegistryOnce sync.Once
	defaultRegistry     *Registry
	defaultRegistryErr  error
)

// Load decodes, validates, and indexes the embedded SVG icon registry.
func Load() (*Registry, error) {
	defaultRegistryOnce.Do(func() {
		defaultRegistry, defaultRegistryErr = loadFromYAML(embeddedIconsYAML)
	})
	return defaultRegistry, defaultRegistryErr
}

func loadFromYAML(data []byte) (*Registry, error) {
	var f iconsFile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("decode icons yaml: %w", err)
	}
	if f.SchemaVersion != "v1" {
		return nil, fmt.Errorf("unsupported icons schema_version %q", f.SchemaVersion)
	}
	if len(f.Icons) == 0 {
		return nil, fmt.Errorf("icons registry must contain at least one icon")
	}

	keys := make([]string, 0, len(f.Icons))
	for k := range f.Icons {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	svgs := make(map[string]string, len(keys))
	dataURIs := make(map[string]string, len(keys))
	for _, key := range keys {
		if strings.TrimSpace(key) == "" {
			return nil, fmt.Errorf("icon key must not be empty")
		}
		rawSVG := strings.TrimSpace(f.Icons[key].SVG)
		if err := ValidateSVG(rawSVG); err != nil {
			return nil, fmt.Errorf("invalid SVG for icon %q: %w", key, err)
		}
		svgs[key] = rawSVG
		dataURIs[key] = "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(rawSVG))
	}

	return &Registry{
		svgs:     svgs,
		dataURIs: dataURIs,
		keys:     keys,
	}, nil
}

// Has reports whether key is registered in the icon registry.
func (r *Registry) Has(key string) bool {
	_, ok := r.svgs[key]
	return ok
}

// ValidKeys returns a sorted copy of all registered icon keys.
func (r *Registry) ValidKeys() []string {
	return slices.Clone(r.keys)
}

// SVG returns the validated raw SVG markup for key and whether it exists.
func (r *Registry) SVG(key string) (string, bool) {
	svg, ok := r.svgs[key]
	return svg, ok
}

// DataURI returns the base64 SVG data URI for key, falling back to DefaultIconKey when unregistered.
func (r *Registry) DataURI(key string) string {
	if uri, ok := r.dataURIs[key]; ok {
		return uri
	}
	return r.dataURIs[DefaultIconKey]
}
