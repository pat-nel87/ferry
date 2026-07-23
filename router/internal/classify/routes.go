package classify

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// RoutesFile is the parsed routes.yaml: route taxonomy and labeled examples.
type RoutesFile struct {
	SchemaVersion  int        `yaml:"schema_version"`
	EmbeddingModel string     `yaml:"embedding_model"`
	Routes         []RouteDef `yaml:"routes"`
}

// RouteDef is one route's definition.
type RouteDef struct {
	Name        string   `yaml:"name"`
	Description string   `yaml:"description"`
	Examples    []string `yaml:"examples"`
}

// LoadRoutesFile reads and parses routes.yaml.
func LoadRoutesFile(path string) (*RoutesFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("load routes %s: %w", path, err)
	}
	var rf RoutesFile
	if err := yaml.Unmarshal(data, &rf); err != nil {
		return nil, fmt.Errorf("parse routes %s: %w", path, err)
	}
	if len(rf.Routes) == 0 {
		return nil, fmt.Errorf("routes file has no routes")
	}
	return &rf, nil
}

// EmbedFunc embeds a single string. Injected so build and validate need no
// direct dependency on the HTTP client.
type EmbedFunc func(ctx context.Context, text string) ([]float32, error)

// EmbedRoutes embeds every example, returning per-route vectors. Examples that
// fail to embed abort the whole operation, since a partial centroid is worse
// than a clear failure.
func EmbedRoutes(ctx context.Context, rf *RoutesFile, embed EmbedFunc) (map[string][][]float32, error) {
	out := make(map[string][][]float32)
	for _, route := range rf.Routes {
		for i, ex := range route.Examples {
			vec, err := embed(ctx, ex)
			if err != nil {
				return nil, fmt.Errorf("embed route %q example %d: %w", route.Name, i, err)
			}
			out[route.Name] = append(out[route.Name], vec)
		}
	}
	return out, nil
}

// BuildCentroids averages and normalizes per-route vectors into centroids.
func BuildCentroids(vecs map[string][][]float32, model, buildTime string) (*Centroids, error) {
	c := &Centroids{
		SchemaVersion: CentroidsSchemaVersion,
		Model:         model,
		BuildTime:     buildTime,
		Routes:        make(map[string]RouteCentroid),
	}
	for route, list := range vecs {
		if len(list) == 0 {
			continue
		}
		mean, err := meanVector(list)
		if err != nil {
			return nil, fmt.Errorf("route %q: %w", route, err)
		}
		if c.Dimension == 0 {
			c.Dimension = len(mean)
		} else if len(mean) != c.Dimension {
			return nil, fmt.Errorf("route %q dimension %d != %d", route, len(mean), c.Dimension)
		}
		c.Routes[route] = RouteCentroid{
			Vector:       normalize(mean),
			ExampleCount: len(list),
		}
	}
	if len(c.Routes) == 0 {
		return nil, fmt.Errorf("no centroids built (all routes empty)")
	}
	return c, nil
}

func meanVector(list [][]float32) ([]float32, error) {
	dim := len(list[0])
	if dim == 0 {
		return nil, fmt.Errorf("zero-dimension vector")
	}
	sum := make([]float64, dim)
	for _, v := range list {
		if len(v) != dim {
			return nil, fmt.Errorf("inconsistent vector dimension %d != %d", len(v), dim)
		}
		for i, x := range v {
			sum[i] += float64(x)
		}
	}
	mean := make([]float32, dim)
	for i, s := range sum {
		mean[i] = float32(s / float64(len(list)))
	}
	return mean, nil
}

// ConfusionMatrix holds leave-one-out validation results.
type ConfusionMatrix struct {
	// Counts[actual][predicted] = number of held-out examples.
	Counts  map[string]map[string]int
	Total   int
	Correct int
}

// Accuracy returns the fraction of held-out examples routed to their own label.
func (m ConfusionMatrix) Accuracy() float64 {
	if m.Total == 0 {
		return 0
	}
	return float64(m.Correct) / float64(m.Total)
}

// ValidateConfig is a placeholder for future validation knobs (none needed yet).
type ValidateConfig struct{}

// Validate runs leave-one-out over the embedded examples: hold out each example,
// rebuild centroids from the rest, classify the held-out vector against all
// routes (unrestricted), and tally predicted vs actual.
func Validate(vecs map[string][][]float32, cfg ValidateConfig) ConfusionMatrix {
	routes := sortedKeys(vecs)
	m := ConfusionMatrix{Counts: make(map[string]map[string]int)}
	for _, r := range routes {
		m.Counts[r] = make(map[string]int)
	}

	for _, actual := range routes {
		for held := 0; held < len(vecs[actual]); held++ {
			cent := looCentroids(vecs, actual, held)
			predicted := nearestRoute(vecs[actual][held], cent)
			m.Counts[actual][predicted]++
			m.Total++
			if predicted == actual {
				m.Correct++
			}
		}
	}
	_ = cfg
	return m
}

// FormatConfusion renders a confusion matrix and overall accuracy as text.
func FormatConfusion(m ConfusionMatrix) string {
	routes := make([]string, 0, len(m.Counts))
	for r := range m.Counts {
		routes = append(routes, r)
	}
	sort.Strings(routes)

	var b strings.Builder
	fmt.Fprintf(&b, "leave-one-out validation: %d examples, accuracy %.1f%%\n\n",
		m.Total, m.Accuracy()*100)
	fmt.Fprintf(&b, "%-12s", "actual\\pred")
	for _, r := range routes {
		fmt.Fprintf(&b, "%10s", r)
	}
	fmt.Fprintf(&b, "%10s\n", "recall")
	for _, actual := range routes {
		fmt.Fprintf(&b, "%-12s", actual)
		rowTotal, correct := 0, 0
		for _, pred := range routes {
			n := m.Counts[actual][pred]
			rowTotal += n
			if pred == actual {
				correct = n
			}
			fmt.Fprintf(&b, "%10d", n)
		}
		recall := 0.0
		if rowTotal > 0 {
			recall = float64(correct) / float64(rowTotal) * 100
		}
		fmt.Fprintf(&b, "%9.0f%%\n", recall)
	}
	return b.String()
}

// looCentroids builds normalized centroids from all vectors except one held-out
// example of one route.
func looCentroids(vecs map[string][][]float32, holdRoute string, holdIdx int) map[string][]float32 {
	out := make(map[string][]float32)
	for route, list := range vecs {
		var kept [][]float32
		for i, v := range list {
			if route == holdRoute && i == holdIdx {
				continue
			}
			kept = append(kept, v)
		}
		if len(kept) == 0 {
			continue
		}
		mean, err := meanVector(kept)
		if err != nil {
			continue
		}
		out[route] = normalize(mean)
	}
	return out
}

// nearestRoute returns the route whose centroid is most cosine-similar to v.
func nearestRoute(v []float32, centroids map[string][]float32) string {
	best, bestSim := "", -2.0
	for _, route := range sortedCentroidKeys(centroids) {
		sim := cosine(v, centroids[route])
		if sim > bestSim {
			bestSim = sim
			best = route
		}
	}
	return best
}

func sortedKeys(m map[string][][]float32) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedCentroidKeys(m map[string][]float32) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
