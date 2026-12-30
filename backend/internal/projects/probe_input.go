package projects

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type probeResult struct {
	version         string
	observedAt      time.Time
	status, failure string
	nodes, ready    *int
	details         []byte
}

type nodeSample struct {
	Name          string   `json:"name"`
	Ready         string   `json:"ready"`
	Unschedulable *bool    `json:"unschedulable"`
	Pressure      []string `json:"pressure"`
	OS            string   `json:"os"`
	Arch          string   `json:"arch"`
	Kubelet       string   `json:"kubelet"`
	CPU           *int64   `json:"cpu_millis"`
	Memory        *int64   `json:"memory_mib"`
}

type vmSample struct {
	Port   int    `json:"port"`
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	Kernel string `json:"kernel"`
	CPUs   int    `json:"cpus"`
	Memory int64  `json:"memory_mib"`
	Total  int64  `json:"disk_total_mib"`
	Free   *int64 `json:"disk_free_mib"`
}

var (
	systemName   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_/.+():,\[\] -]{0,127}$`)
	architecture = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,32}$`)
	versionText  = regexp.MustCompile(`^[a-zA-Z0-9_.+-]{1,128}$`)
	utcStamp     = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z$`)
)

func validSystem(os, arch, version string) bool {
	return systemName.MatchString(os) && strings.TrimSpace(os) == os && architecture.MatchString(arch) && versionText.MatchString(version)
}

func (n nodeSample) valid() bool {
	if len(n.Name) > 253 || !validSystem(n.OS, n.Arch, n.Kubelet) || n.Unschedulable == nil || n.Pressure == nil ||
		n.CPU == nil || *n.CPU < 0 || *n.CPU > 1000<<20 || n.Memory == nil || *n.Memory < 0 || *n.Memory > 1<<40 ||
		n.Ready != "true" && n.Ready != "false" && n.Ready != "unknown" {
		return false
	}
	for label := range strings.SplitSeq(n.Name, ".") {
		if !namespacePattern.MatchString(label) {
			return false
		}
	}
	allowed := map[string]bool{"memory": true, "disk": true, "pid": true, "network": true}
	for _, p := range n.Pressure {
		if !allowed[p] {
			return false
		}
		delete(allowed, p)
	}
	return true
}

// Decode each result as a closed schema. In particular, missing booleans,
// zero capacities and empty node arrays are distinct from null or omission.
func decodeProbe(r *http.Request, kind string) (probeResult, bool) {
	var in struct {
		Version    string         `json:"version"`
		ObservedAt string         `json:"observed_at"`
		Error      jsontext.Value `json:"error"`
		Kubernetes jsontext.Value `json:"kubernetes"`
		VM         jsontext.Value `json:"vm"`
	}
	var out probeResult
	strict := json.RejectUnknownMembers(true)
	if json.UnmarshalRead(r.Body, &in, strict) != nil || positive(in.Version) == 0 {
		return out, false
	}
	at, err := time.Parse(time.RFC3339Nano, in.ObservedAt)
	if err != nil || !utcStamp.MatchString(in.ObservedAt) {
		return out, false
	}
	out.version, out.observedAt, out.status = in.Version, at, "ok"
	switch {
	case in.Error != nil && in.Kubernetes == nil && in.VM == nil:
		if json.Unmarshal(in.Error, &out.failure) != nil {
			return out, false
		}
		switch out.failure {
		case "timeout", "unreachable", "permission_denied", "identity_mismatch", "invalid_response", "tool_unavailable", "too_many_nodes":
			out.status = "failed"
		default:
			return out, false
		}
	case kind == "vm" && in.VM != nil && in.Error == nil && in.Kubernetes == nil:
		var v vmSample
		if json.Unmarshal(in.VM, &v, strict) != nil || !validSystem(v.OS, v.Arch, v.Kernel) ||
			v.Port < 1 || v.Port > 65535 || v.CPUs < 1 || v.CPUs > 1<<20 || v.Memory < 1 || v.Memory > 1<<40 ||
			v.Total < 1 || v.Total > 1<<40 || v.Free == nil || *v.Free < 0 || *v.Free > v.Total {
			return out, false
		}
		out.details = in.VM
	case kind == "kubernetes" && in.Kubernetes != nil && in.Error == nil && in.VM == nil:
		var k struct {
			Version string       `json:"version"`
			Nodes   []nodeSample `json:"nodes"`
		}
		if json.Unmarshal(in.Kubernetes, &k, strict) != nil || !versionText.MatchString(k.Version) || k.Nodes == nil || len(k.Nodes) > 80 {
			return out, false
		}
		seen := make(map[string]bool, len(k.Nodes))
		count, ready := len(k.Nodes), 0
		for _, n := range k.Nodes {
			if !n.valid() || seen[n.Name] {
				return out, false
			}
			seen[n.Name] = true
			if n.Ready == "true" {
				ready++
			}
			if *n.Unschedulable || len(n.Pressure) > 0 {
				out.status = "degraded"
			}
		}
		if count == 0 || ready < count {
			out.status = "degraded"
		}
		out.nodes, out.ready, out.details = &count, &ready, in.Kubernetes
	default:
		return out, false
	}
	return out, true
}
