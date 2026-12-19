package gatewayapi

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/util/sets"
	gatewayfeatures "sigs.k8s.io/gateway-api/pkg/features"
)

type featureSupportRow struct {
	feature                    string
	group                      string
	channel                    string
	defaultSupport             string
	experimentalRuntimeSupport string
	position                   string
}

type upstreamFeatureDoc struct {
	group   string
	channel string
}

func featureSupportDocPath(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate supported_features_docs_test.go via runtime.Caller")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "docs", "gateway-api-feature-support.md")
}

func TestFeatureSupportDocMatchesGatewayAPIVersion(t *testing.T) {
	docPath := featureSupportDocPath(t)
	content, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read %s: %v", docPath, err)
	}
	heading, _, _ := strings.Cut(string(content), "\n")
	heading = strings.TrimSpace(heading)
	const prefix = "# Gateway API "
	const suffix = " Feature Support"
	if !strings.HasPrefix(heading, prefix) || !strings.HasSuffix(heading, suffix) {
		t.Fatalf("feature support doc title = %q, want %q", heading, "# Gateway API v<version> Feature Support")
	}
	wantVersion := strings.TrimSuffix(strings.TrimPrefix(heading, prefix), suffix)

	goModPath := filepath.Join(filepath.Dir(docPath), "..", "go.mod")
	goMod, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatalf("read %s: %v", goModPath, err)
	}
	gotVersion := ""
	for _, line := range strings.Split(string(goMod), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "sigs.k8s.io/gateway-api" {
			gotVersion = fields[1]
			break
		}
	}
	if gotVersion == "" {
		t.Fatalf("%s does not require sigs.k8s.io/gateway-api", goModPath)
	}
	if wantVersion != gotVersion {
		t.Errorf("feature support doc title version = %q, want go.mod gateway-api version %q", wantVersion, gotVersion)
	}
}

func TestFeatureSupportDocMatchesSupportedFeatureSets(t *testing.T) {
	docPath := featureSupportDocPath(t)
	content, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read %s: %v", docPath, err)
	}
	doc := string(content)

	rows := parseFeatureSupportMatrix(t, doc)
	upstream := upstreamMatrixFeatures()
	defaultSet := SupportedFeatureNameSetForOptions(FeatureOptions{EnableExperimentalGateway: false})
	experimentalSet := SupportedFeatureNameSetForOptions(FeatureOptions{EnableExperimentalGateway: true})

	seen := map[string]bool{}
	for _, row := range rows {
		if seen[row.feature] {
			t.Errorf("duplicate support matrix row for feature %s", row.feature)
		}
		seen[row.feature] = true

		info, ok := upstream[row.feature]
		if !ok {
			t.Errorf("support matrix row %s is not an upstream extended or experimental-channel feature", row.feature)
			continue
		}
		if row.group != info.group {
			t.Errorf("support matrix row %s Upstream Group = %q, want %q", row.feature, row.group, info.group)
		}
		if row.channel != info.channel {
			t.Errorf("support matrix row %s Upstream Channel = %q, want %q", row.feature, row.channel, info.channel)
		}

		name := gatewayfeatures.FeatureName(row.feature)
		wantDefault := yesNo(defaultSet.Has(name))
		wantExperimental := yesNo(experimentalSet.Has(name))
		if row.defaultSupport != wantDefault {
			t.Errorf("support matrix row %s Default Support = %q, want %q", row.feature, row.defaultSupport, wantDefault)
		}
		if row.experimentalRuntimeSupport != wantExperimental {
			t.Errorf("support matrix row %s Experimental Runtime Support = %q, want %q", row.feature, row.experimentalRuntimeSupport, wantExperimental)
		}
		wantPosition := featureSupportPosition(wantDefault, wantExperimental)
		if row.position != wantPosition {
			t.Errorf("support matrix row %s Current Nantian Position = %q, want %q", row.feature, row.position, wantPosition)
		}
	}

	for name := range upstream {
		if !seen[name] {
			t.Errorf("support matrix is missing row for upstream feature %s", name)
		}
	}

	assertNantianSpecificDeclarations(t, doc)
}

func TestUpstreamMatrixFeaturesCoverGatewayAPIFeatureSets(t *testing.T) {
	expected := sets.New[string]()
	for feature := range gatewayfeatures.AllFeatures {
		if feature.Channel == gatewayfeatures.FeatureChannelExperimental {
			expected.Insert(string(feature.Name))
		}
	}
	for _, featureSet := range upstreamFeatureSets() {
		for _, feature := range featureSet.features {
			expected.Insert(string(feature.Name))
		}
	}

	actual := upstreamMatrixFeatures()
	var missing, unexpected []string
	for name := range expected {
		if _, ok := actual[name]; !ok {
			missing = append(missing, name)
		}
	}
	for name := range actual {
		if !expected.Has(name) {
			unexpected = append(unexpected, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(unexpected)
	if len(missing) > 0 {
		t.Errorf("upstreamMatrixFeatures() is missing upstream extended/experimental features: %v", missing)
	}
	if len(unexpected) > 0 {
		t.Errorf("upstreamMatrixFeatures() lists non-upstream extended/experimental features: %v", unexpected)
	}
}

func parseFeatureSupportMatrix(t *testing.T, content string) []featureSupportRow {
	t.Helper()
	section := markdownSection(t, content, "## Support Matrix")
	var rows []featureSupportRow
	for _, line := range strings.Split(section, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "|") {
			continue
		}
		cells := splitMarkdownRow(trimmed)
		if len(cells) == 0 || cells[0] == "Feature" || strings.HasPrefix(cells[0], "---") {
			continue
		}
		if len(cells) != 6 {
			t.Fatalf("malformed support matrix row %q: got %d columns, want 6", line, len(cells))
		}
		rows = append(rows, featureSupportRow{
			feature:                    cells[0],
			group:                      cells[1],
			channel:                    cells[2],
			defaultSupport:             cells[3],
			experimentalRuntimeSupport: cells[4],
			position:                   cells[5],
		})
	}
	return rows
}

func assertNantianSpecificDeclarations(t *testing.T, content string) {
	t.Helper()
	declared := parseNantianSpecificDeclarations(t, content)
	knownUpstream := upstreamFeatureNameSet()
	want := map[string]bool{}
	for name := range SupportedFeatureNameSet() {
		if knownUpstream.Has(name) {
			continue
		}
		want[string(name)] = true
		if !declared[string(name)] {
			t.Errorf("Nantian-specific feature %s is missing from the declarations section", name)
		}
	}
	for name := range declared {
		if !want[name] {
			t.Errorf("unexpected Nantian-specific feature %s in the declarations section", name)
		}
	}
}

func parseNantianSpecificDeclarations(t *testing.T, content string) map[string]bool {
	t.Helper()
	section := markdownSection(t, content, "## Nantian-Specific Declarations Outside The Upstream Matrix")
	out := map[string]bool{}
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		for _, match := range backtickNamePattern.FindAllStringSubmatch(line, -1) {
			if len(match) == 2 {
				out[match[1]] = true
			}
		}
	}
	return out
}

var backtickNamePattern = regexp.MustCompile("`([^`]+)`")

func markdownSection(t *testing.T, content, heading string) string {
	t.Helper()
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	start := -1
	for i, line := range lines {
		if strings.TrimRight(line, " \t") == heading {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatalf("feature support doc is missing heading %q", heading)
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimRight(lines[i], " \t"), "## ") {
			end = i
			break
		}
	}
	return strings.Join(lines[start+1:end], "\n")
}

func splitMarkdownRow(line string) []string {
	line = strings.TrimSpace(strings.Trim(line, "|"))
	raw := strings.Split(line, "|")
	cells := make([]string, 0, len(raw))
	for _, cell := range raw {
		cells = append(cells, strings.TrimSpace(cell))
	}
	return cells
}

type upstreamFeatureSet struct {
	group    string
	features []gatewayfeatures.Feature
}

func upstreamFeatureSets() []upstreamFeatureSet {
	udpRouteFeatures := make([]gatewayfeatures.Feature, 0, len(gatewayfeatures.UDPRouteFeatures))
	for _, feature := range gatewayfeatures.UDPRouteFeatures {
		udpRouteFeatures = append(udpRouteFeatures, feature)
	}
	return []upstreamFeatureSet{
		{group: "Gateway ext", features: gatewayfeatures.GatewayExtendedFeatures.UnsortedList()},
		{group: "GRPCRoute ext", features: gatewayfeatures.GRPCRouteExtendedFeatures.UnsortedList()},
		{group: "HTTPRoute ext", features: gatewayfeatures.HTTPRouteExtendedFeatures.UnsortedList()},
		{group: "TLSRoute ext", features: gatewayfeatures.TLSRouteExtendedFeatures.UnsortedList()},
		{group: "Mesh ext", features: gatewayfeatures.MeshExtendedFeatures.UnsortedList()},
		{group: "BackendTLSPolicy ext", features: gatewayfeatures.BackendTLSPolicyExtendedFeatures.UnsortedList()},
		{group: "UDPRoute", features: udpRouteFeatures},
	}
}

func upstreamMatrixFeatures() map[string]upstreamFeatureDoc {
	out := map[string]upstreamFeatureDoc{}
	for _, featureSet := range upstreamFeatureSets() {
		for _, feature := range featureSet.features {
			out[string(feature.Name)] = upstreamFeatureDoc{
				group:   featureSet.group,
				channel: string(feature.Channel),
			}
		}
	}
	return out
}

func upstreamFeatureNameSet() sets.Set[gatewayfeatures.FeatureName] {
	names := sets.New[gatewayfeatures.FeatureName]()
	for feature := range gatewayfeatures.AllFeatures {
		names.Insert(feature.Name)
	}
	for name := range gatewayfeatures.UDPRouteFeatures {
		names.Insert(name)
	}
	return names
}

func yesNo(value bool) string {
	if value {
		return "Yes"
	}
	return "No"
}

func featureSupportPosition(defaultSupport, experimentalRuntimeSupport string) string {
	switch {
	case experimentalRuntimeSupport != "Yes":
		return "Not supported"
	case defaultSupport == "Yes":
		return "Supported"
	default:
		return "Experimental runtime only"
	}
}
