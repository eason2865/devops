package insights

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

// Decode only display fields. Never expose complete Pod specs, container
// arguments, annotations, free-form event messages or environment variables.
type meta struct {
	Name, UID         string
	Labels            map[string]string
	DeletionTimestamp *time.Time
}
type kubeItem struct {
	Metadata meta
	Spec     struct {
		NodeName, ClusterIP, Type string
		Replicas                  int
		Selector                  json.RawMessage
		Ports                     []struct {
			Port     int
			Protocol string
		}
		Containers []struct{ Name, Image string }
	}
	Status struct {
		ReadyReplicas, NumberReady, DesiredNumberScheduled int
		Phase, Reason, PodIP                               string
		Conditions                                         []struct{ Type, Status, Reason string }
		ContainerStatuses                                  []struct {
			Name             string
			RestartCount     int
			State, LastState struct {
				Waiting    *struct{ Reason string }
				Terminated *struct {
					Reason   string
					ExitCode int
				}
			}
		}
	}
	InvolvedObject struct{ UID, Kind, Name string }
	Reason, Type   string
	Count          int
	LastTimestamp  time.Time
}
type podInfo struct {
	Name     string   `json:"name"`
	Node     string   `json:"node"`
	IP       string   `json:"ip"`
	Phase    string   `json:"phase"`
	Ready    bool     `json:"ready"`
	Images   []string `json:"images"`
	Restarts int      `json:"restarts"`
	Problems []string `json:"problems"`
}
type workload struct {
	Kind      string    `json:"kind"`
	Name      string    `json:"name"`
	Desired   int       `json:"desired"`
	Ready     int       `json:"ready"`
	Pods      []podInfo `json:"pods"`
	Endpoints []string  `json:"endpoints"`
	Problems  []string  `json:"problems"`
}
type warning struct {
	Object string    `json:"object"`
	Reason string    `json:"reason"`
	Count  int       `json:"count"`
	Time   time.Time `json:"time"`
}
type snapshot struct {
	Namespace string     `json:"namespace"`
	Workloads []workload `json:"workloads"`
	Warnings  []warning  `json:"warnings"`
	Errors    []string   `json:"errors"`
}
type inventory struct {
	At       time.Time
	Bindings map[string][]string
	Data     map[string]snapshot
}

var latest atomic.Pointer[inventory]

func services(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	key := r.PathValue("id")
	if key == "" {
		if !a.Admin {
			return nil, api.Fail(403, "forbidden", "当前账号没有操作权限。")
		}
		key = "admin"
	} else if err := api.Require(r, tx, a, "monitor.view"); err != nil {
		return nil, err
	}
	view := latest.Load()
	if view == nil {
		return nil, api.Fail(503, "runtime_unavailable", "运行状态暂不可用")
	}
	result := []snapshot{}
	for _, ns := range view.Bindings[key] {
		result = append(result, view.Data[ns])
	}
	return map[string]any{"observed_at": view.At, "items": result}, nil
}

const saDir = "/var/run/secrets/kubernetes.io/serviceaccount/"

var namespacePattern = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func bindings(self string) (map[string][]string, error) {
	b := map[string][]string{}
	raw, err := os.ReadFile("/run/devops-runtime/targets.json")
	if err == nil {
		if json.Unmarshal(raw, &b) != nil || b == nil {
			return nil, errors.New("invalid targets")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	all := map[string]bool{self: true}
	for _, values := range b {
		for _, ns := range values {
			if !namespacePattern.MatchString(ns) {
				return nil, errors.New("invalid namespace")
			}
			all[ns] = true
		}
	}
	b["admin"] = slices.Sorted(maps.Keys(all))
	return b, nil
}

// Poll independently of browser requests, outside any database transaction.
// A failed refresh replaces old status instead of reporting stale health.
func Observe(ctx context.Context) {
	ca, err := os.ReadFile(saDir + "ca.crt")
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(ca) {
		return
	}
	ns, err := os.ReadFile(saDir + "namespace")
	if err != nil {
		return
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		config, e := bindings(strings.TrimSpace(string(ns)))
		token, err := os.ReadFile(saDir + "token")
		if e != nil || err != nil {
			latest.Store(nil)
		} else {
			round, cancel := context.WithTimeout(ctx, 12*time.Second)
			result := &inventory{Bindings: config, Data: map[string]snapshot{}}
			for _, namespace := range config["admin"] {
				result.Data[namespace] = collect(namespace, func(path string) ([]kubeItem, error) {
					return readItems(round, client, strings.TrimSpace(string(token)), path)
				})
			}
			cancel()
			result.At = time.Now().UTC()
			latest.Store(result)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func readItems(ctx context.Context, c *http.Client, token, path string) ([]kubeItem, error) {
	var out []kubeItem
	cursor := ""
	for i := 0; i < 20; i++ {
		req, err := http.NewRequestWithContext(ctx, "GET", "https://kubernetes.default.svc"+path+"?limit=250&continue="+url.QueryEscape(cursor), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := c.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return nil, errors.New(strconv.Itoa(resp.StatusCode))
		}
		var page struct {
			Metadata struct{ Continue string }
			Items    []kubeItem
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return nil, errors.New("decode")
		}
		out = append(out, page.Items...)
		cursor = page.Metadata.Continue
		if cursor == "" {
			return out, nil
		}
	}
	return nil, errors.New("limit")
}
func podDetails(p kubeItem) podInfo {
	info := podInfo{Name: p.Metadata.Name, Node: p.Spec.NodeName, IP: p.Status.PodIP, Phase: p.Status.Phase, Problems: []string{}, Images: []string{}}
	if p.Status.Reason != "" {
		info.Problems = append(info.Problems, p.Status.Reason)
	}
	for _, c := range p.Spec.Containers {
		info.Images = append(info.Images, c.Image)
	}
	for _, cond := range p.Status.Conditions {
		if cond.Type == "Ready" {
			info.Ready = cond.Status == "True"
		}
		if cond.Status == "False" && cond.Reason != "" {
			info.Problems = append(info.Problems, cond.Reason)
		}
	}
	for _, c := range p.Status.ContainerStatuses {
		info.Restarts += c.RestartCount
		if w := c.State.Waiting; w != nil {
			info.Problems = append(info.Problems, c.Name+": "+w.Reason)
		}
		for _, term := range []*struct {
			Reason   string
			ExitCode int
		}{c.State.Terminated, c.LastState.Terminated} {
			if term != nil && term.ExitCode != 0 {
				info.Problems = append(info.Problems, c.Name+": "+term.Reason+" ("+strconv.Itoa(term.ExitCode)+")")
			}
		}
	}
	if p.Metadata.DeletionTimestamp != nil {
		info.Phase = "Terminating"
		info.Ready = false
	}
	return info
}
func matches(labels, sel map[string]string) bool {
	if len(sel) == 0 {
		return false
	}
	for k, v := range sel {
		if x, ok := labels[k]; !ok || x != v {
			return false
		}
	}
	return true
}
func collect(ns string, read func(string) ([]kubeItem, error)) snapshot {
	out := snapshot{ns, []workload{}, []warning{}, []string{}}
	fetch := func(prefix, resource string) []kubeItem {
		items, err := read(prefix + "/namespaces/" + ns + "/" + resource)
		if err != nil {
			msg := "unavailable"
			if err.Error() == "403" {
				msg = "forbidden"
			}
			out.Errors = append(out.Errors, resource+": "+msg)
		}
		return items
	}
	pods := fetch("/api/v1", "pods")
	svcs := fetch("/api/v1", "services")
	for _, kind := range []string{"Deployment", "StatefulSet", "DaemonSet"} {
		for _, d := range fetch("/apis/apps/v1", strings.ToLower(kind)+"s") {
			w := workload{kind, d.Metadata.Name, d.Spec.Replicas, d.Status.ReadyReplicas, []podInfo{}, []string{}, []string{}}
			if kind == "DaemonSet" {
				w.Desired = d.Status.DesiredNumberScheduled
				w.Ready = d.Status.NumberReady
			}
			var selector struct {
				MatchLabels      map[string]string
				MatchExpressions []json.RawMessage
			}
			if json.Unmarshal(d.Spec.Selector, &selector) != nil || len(selector.MatchExpressions) > 0 || len(selector.MatchLabels) == 0 {
				w.Problems = append(w.Problems, "UnsupportedSelector")
				selector.MatchLabels = nil
			}
			for _, cond := range d.Status.Conditions {
				if (cond.Type == "ReplicaFailure" && cond.Status == "True" || cond.Type == "Progressing" && cond.Status == "False") && cond.Reason != "" {
					w.Problems = append(w.Problems, cond.Reason)
				}
			}
			for _, p := range pods {
				if !matches(p.Metadata.Labels, selector.MatchLabels) {
					continue
				}
				w.Pods = append(w.Pods, podDetails(p))
			}
			for _, svc := range svcs {
				var sel map[string]string
				if json.Unmarshal(svc.Spec.Selector, &sel) != nil || len(sel) == 0 {
					continue
				}
				ok := matches(selector.MatchLabels, sel)
				for _, p := range pods {
					if matches(p.Metadata.Labels, selector.MatchLabels) && matches(p.Metadata.Labels, sel) {
						ok = true
						break
					}
				}
				if ok {
					for _, port := range svc.Spec.Ports {
						w.Endpoints = append(w.Endpoints, svc.Metadata.Name+":"+strconv.Itoa(port.Port)+"/"+port.Protocol+" · "+svc.Spec.ClusterIP)
					}
				}
			}
			out.Workloads = append(out.Workloads, w)
		}
	}
	for _, e := range fetch("/api/v1", "events") {
		if e.Type == "Warning" {
			out.Warnings = append(out.Warnings, warning{e.InvolvedObject.Kind + "/" + e.InvolvedObject.Name, e.Reason, e.Count, e.LastTimestamp})
		}
	}
	slices.SortFunc(out.Warnings, func(a, b warning) int { return b.Time.Compare(a.Time) })
	if len(out.Warnings) > 50 {
		out.Warnings = out.Warnings[:50]
	}
	return out
}
