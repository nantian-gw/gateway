package ci

import (
	"io/fs"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type prometheusRule struct {
	Record string `yaml:"record"`
	Alert  string `yaml:"alert"`
	Expr   string `yaml:"expr"`
}

type prometheusRuleGroup struct {
	Name  string           `yaml:"name"`
	Rules []prometheusRule `yaml:"rules"`
}

type nativeRulesFile struct {
	Groups []prometheusRuleGroup `yaml:"groups"`
}

type operatorRulesFile struct {
	Spec struct {
		Groups []prometheusRuleGroup `yaml:"groups"`
	} `yaml:"spec"`
}

var (
	prometheusBundleMetricRE = regexp.MustCompile(`\bnantian_[a-zA-Z0-9_]+\b`)
	goMetricLiteralRE        = regexp.MustCompile("[\"\x60](nantian_[a-zA-Z0-9_]+)[\"\x60]")
)

// Metrics emitted by the Rust data plane (nantian-gw/dataplane) that the
// Prometheus bundle may reference. The data plane source lives in a sibling
// repository, so keep this list in sync when rules start using new metrics.
var dataplaneEmittedMetrics = map[string]struct{}{
	"nantian_gateway_dataplane_ready":                          {},
	"nantian_gw_dataplane_ready":                               {},
	"nantian_gateway_dataplane_admin_requests_total":           {},
	"nantian_gateway_dataplane_admin_request_duration_seconds": {},
}

func TestDataplanePrometheusRulesStayInSync(t *testing.T) {
	native := loadNativeRules(t, repoPath("deploy", "observability", "prometheus", "native", "prometheus-dataplane-rules.yaml"))
	operator := loadOperatorRules(t, repoPath("deploy", "observability", "prometheus", "operator", "prometheusrule-dataplane.yaml"))

	if len(native.Groups) == 0 {
		t.Fatal("native dataplane rules file has no groups")
	}
	if !reflect.DeepEqual(native.Groups, operator.Spec.Groups) {
		t.Fatal("native and Prometheus Operator dataplane rules drifted; update both files identically")
	}
}

func TestPrometheusBundleReferencesEmittedMetrics(t *testing.T) {
	native := loadNativeRules(t, repoPath("deploy", "observability", "prometheus", "native", "prometheus-dataplane-rules.yaml"))
	operator := loadOperatorRules(t, repoPath("deploy", "observability", "prometheus", "operator", "prometheusrule-dataplane.yaml"))

	definedRecords := map[string]struct{}{}
	for _, group := range append(native.Groups, operator.Spec.Groups...) {
		for _, rule := range group.Rules {
			if rule.Record != "" {
				definedRecords[rule.Record] = struct{}{}
			}
		}
	}

	emitted := gatewayEmittedMetrics(t)
	for name := range dataplaneEmittedMetrics {
		emitted[name] = struct{}{}
	}

	referenced := map[string]struct{}{}
	bundleRoot := repoPath("deploy", "observability", "prometheus")
	err := filepath.WalkDir(bundleRoot, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".yaml", ".yml", ".md":
		default:
			return nil
		}
		for _, match := range prometheusBundleMetricRE.FindAllString(string(readFile(t, path)), -1) {
			referenced[match] = struct{}{}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", bundleRoot, err)
	}

	var missing []string
	for name := range referenced {
		if _, ok := definedRecords[name]; ok {
			continue
		}
		if isEmittedMetric(name, emitted) {
			continue
		}
		missing = append(missing, name)
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("Prometheus bundle references metrics not emitted by gateway or dataplane: %s", strings.Join(missing, ", "))
	}
}

func TestDataplaneAvailabilityRulesUseReadinessGauge(t *testing.T) {
	native := loadNativeRules(t, repoPath("deploy", "observability", "prometheus", "native", "prometheus-dataplane-rules.yaml"))

	got := map[string]string{}
	for _, group := range native.Groups {
		for _, rule := range group.Rules {
			got[rule.Record] = strings.TrimSpace(rule.Expr)
		}
	}

	want := map[string]string{
		"nantian_gateway_dataplane_ready_replicas":     "sum by (namespace, job) (nantian_gateway_dataplane_ready)",
		"nantian_gateway_dataplane_targets":            "count by (namespace, job) (nantian_gateway_dataplane_ready)",
		"nantian_gateway_dataplane_not_ready_replicas": "count by (namespace, job) (nantian_gateway_dataplane_ready == 0)",
	}
	for record, expr := range want {
		if got[record] != expr {
			t.Errorf("rule %s expr = %q, want %q", record, got[record], expr)
		}
	}
}

func loadNativeRules(t *testing.T, path string) nativeRulesFile {
	t.Helper()

	var rules nativeRulesFile
	if err := yaml.Unmarshal(readFile(t, path), &rules); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return rules
}

func loadOperatorRules(t *testing.T, path string) operatorRulesFile {
	t.Helper()

	var rules operatorRulesFile
	if err := yaml.Unmarshal(readFile(t, path), &rules); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return rules
}

func gatewayEmittedMetrics(t *testing.T) map[string]struct{} {
	t.Helper()

	metrics := map[string]struct{}{}
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(repoPath(dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			for _, match := range goMetricLiteralRE.FindAllStringSubmatch(string(readFile(t, path)), -1) {
				metrics[match[1]] = struct{}{}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	return metrics
}

func isEmittedMetric(name string, emitted map[string]struct{}) bool {
	candidates := []string{name}
	for _, suffix := range []string{"_bucket", "_count", "_sum"} {
		if base, ok := strings.CutSuffix(name, suffix); ok {
			candidates = append(candidates, base)
		}
	}
	for _, candidate := range candidates {
		if _, ok := emitted[candidate]; ok {
			return true
		}
	}
	return false
}
