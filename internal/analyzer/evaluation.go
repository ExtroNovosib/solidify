package analyzer

import (
	"strconv"
	"strings"
)

// EvaluationMetrics returns review-only copies named by configuration key.
// The findings contract predates structured metrics on some checks. Use their
// stable evidence fields, never localized messages, to recover the measurement.
// Keep Issue.Metrics intact for cache, JSON and SARIF consumers.
func EvaluationMetrics(issue Issue, thresholds map[string]int) []Metric {
	var metrics []Metric
	for _, metric := range issue.Metrics {
		// Low cohesion uses disconnected method components. Its TCC is
		// descriptive and changing min_tcc_percent cannot suppress it.
		if issue.Check == CheckSRPLowCohesionType && metric.Name == "tcc_percent" {
			continue
		}
		if key, op := evaluationKey(issue.Check, metric.Name); key != "" {
			metric.Name = key
			if metric.Comparator == "" {
				metric.Comparator = op
			}
		}
		metrics = append(metrics, metric)
	}

	var fields map[string]string
	fieldValue := func(key string) string {
		if fields == nil {
			_, fields = parseEvidenceIdentity(issue.Evidence)
		}
		return fields[key]
	}
	add := func(key, op string, value int) {
		metrics = append(metrics, Metric{Name: key, Comparator: op, Value: float64(value), Threshold: float64(thresholds[key])})
	}
	number := func(key, op, field string) {
		if value, err := strconv.Atoi(fieldValue(field)); err == nil {
			add(key, op, value)
		}
	}
	count := func(key, op, field string) {
		if list := fieldValue(field); list != "" {
			add(key, op, strings.Count(list, ",")+1)
		}
	}
	switch issue.Check {
	case CheckISPFatInterface:
		number("max_interface_methods", ">", "methods")
	case CheckISPUsageRatio:
		used, err := strconv.Atoi(fieldValue("used"))
		total, totalErr := strconv.Atoi(fieldValue("total"))
		if err == nil && totalErr == nil && total > 0 {
			add("isp_min_methods", ">=", total)
			add(thresholdISPUsage, "<", 100*used/total)
		}
	case CheckISPConsumerRole:
		if total, err := strconv.Atoi(fieldValue("total")); err == nil && total >= 4 {
			number(thresholdISPUsage, "<", "ratio")
		}
	case CheckSRPMixedInputSurface:
		number("max_params", ">", "count")
	case CheckSRPDataClump:
		count("max_params", ">", "parameters")
	case CheckSRPLargeType:
		number("min_large_type_signals", ">=", "signals")
	case CheckSRPLowCohesionType:
		number("min_cohesion_methods", ">=", "methods")
		number("min_cohesion_fields", ">=", "fields")
		if len(issue.Groups) >= 2 {
			add("min_component_methods", ">=", secondLargestGroup(issue.Groups))
		}
	case CheckSRPMixedImportClusters:
		if len(issue.Groups) >= 2 {
			add("min_import_cluster_methods", ">=", secondLargestGroup(issue.Groups))
		}
	case CheckOCPConcreteParameter:
		count("ocp_min_concrete_parameter_methods", ">=", "methods")
	case CheckOCPParallelImplementations:
		count("ocp_min_parallel_functions", ">=", "functions")
		number(thresholdOCPSimilarity, ">=", "similarity")
	case CheckSRPGodType, CheckSRPHighFanOutType, CheckSRPComplexFunction,
		CheckOCPTypeDispatch, CheckOCPDiscriminatorDispatch, CheckOCPClosedFactory, CheckOCPImplementationCoupling:
		// All available measurements are already structured.
	case CheckSRPFlagArgument, CheckSRPTransportWorkflow, CheckISPUnusedDependency, CheckISPStubImplementation,
		CheckISPConstructorRole, CheckOCPRuntimeExhaustiveness, CheckLSPDiscardedRead, CheckLSPNoopDeadline,
		CheckLSPNonExactEOF, CheckLSPNilEmbeddedInterface, CheckDIPConcreteDependency, CheckDIPLayerImport, CheckDIPInterfaceContract,
		CheckDIPWiringOutsideRoot, CheckDIPHiddenConstruction, CheckDIPInfraErrorLeak, CheckDIPTransportLeak:
		// No configurable quantity recorded in the evidence.
	}
	return metrics
}

// Both component checks require at least two groups meeting the size limit.
func secondLargestGroup(groups []SymbolGroup) int {
	var first, second int
	for _, group := range groups {
		size := len(group.Symbols)
		second = max(second, min(first, size))
		first = max(first, size)
	}
	return second
}

func evaluationKey(check CheckID, name string) (key, comparator string) {
	switch name {
	case "loc":
		if check == CheckSRPComplexFunction {
			return "max_func_lines", ">"
		}
		return "max_type_lines", ">"
	case "methods":
		return "max_methods", ">"
	case "exported_methods":
		return "max_exported_methods", ">"
	case "fields":
		return "max_fields", ">"
	case "wmc":
		return "max_type_complexity", ">="
	case "complexity":
		return "max_func_complexity", ">="
	case "tcc_percent":
		return thresholdMinTCC, "<"
	case "atfd":
		return "max_atfd", ">"
	case "fan_out":
		return "max_fanout", ">"
	case "cases", "map_entries", "max_cases":
		return "max_switch_cases", ">"
	case "sites":
		return "ocp_min_dispatch_sites", ">="
	case "shared_variants", "shared_values":
		return "ocp_min_shared_variants", ">="
	case "implementation_imports":
		return "ocp_min_implementation_imports", ">="
	}
	return "", ""
}
