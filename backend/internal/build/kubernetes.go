package build

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const serviceAccount = "/var/run/secrets/kubernetes.io/serviceaccount/"
const jobLabel = "devops-build"

var errCreateUncertain = errors.New("Kubernetes Job creation unconfirmed")

type jobClient struct {
	client                     *http.Client
	endpoint, image, tokenFile string
}

func inCluster(image string) (*jobClient, error) {
	pem, err := os.ReadFile(serviceAccount + "ca.crt")
	if err != nil {
		return nil, err
	}
	ca := x509.NewCertPool()
	if !ca.AppendCertsFromPEM(pem) {
		return nil, errors.New("missing Kubernetes CA")
	}
	ns, err := os.ReadFile(serviceAccount + "namespace")
	if err != nil {
		return nil, err
	}
	return &jobClient{
		image:     image,
		tokenFile: serviceAccount + "token",
		endpoint:  "https://kubernetes.default.svc/apis/batch/v1/namespaces/" + strings.TrimSpace(string(ns)) + "/jobs",
		client: &http.Client{
			Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: ca, MinVersion: tls.VersionTLS12}},
			Timeout:       6 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (c *jobClient) request(ctx context.Context, method, path string, data any, out any) error {
	var body bytes.Buffer
	if data != nil {
		if err := json.NewEncoder(&body).Encode(data); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, &body)
	if err != nil {
		return err
	}
	// Projected ServiceAccount tokens rotate while the Worker runs.
	token, err := os.ReadFile(c.tokenFile)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Content-Type", "application/json")
	res, err := c.client.Do(req)
	if err != nil {
		if method == http.MethodPost {
			return fmt.Errorf("%w: %w", errCreateUncertain, err)
		}
		return err
	}
	defer res.Body.Close()
	// A transport timeout or a proxy error may follow a committed create.
	// A name conflict can also mean this exact attempt already exists.
	if method == http.MethodPost && (res.StatusCode >= 500 || res.StatusCode == http.StatusRequestTimeout || res.StatusCode == http.StatusConflict) {
		return fmt.Errorf("%w: HTTP %d", errCreateUncertain, res.StatusCode)
	}
	if method == "DELETE" && res.StatusCode == http.StatusNotFound {
		return nil
	}
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("Kubernetes Job %s returned HTTP %d", method, res.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out)
	}
	// A 2xx status already acknowledges the mutation. A truncated response
	// body must not turn an accepted create into a failed build.
	_, _ = io.Copy(io.Discard, res.Body)
	return nil
}

type jobStatus struct {
	Metadata struct {
		Name   string
		Labels map[string]string
	}
	Status struct {
		Conditions []struct{ Type, Status string }
	}
}

func jobName(key jobKey, attempt int) string {
	return fmt.Sprintf("build-%d-%d-%d", key.Project, key.Run, attempt)
}

func (j jobStatus) identity() (jobKey, int, bool) {
	labels := j.Metadata.Labels
	p, _ := strconv.ParseInt(labels["project"], 10, 64)
	r, _ := strconv.ParseInt(labels["run"], 10, 64)
	a, _ := strconv.Atoi(labels["attempt"])
	key := jobKey{Project: p, Run: r}
	return key, a, p > 0 && r > 0 && a > 0 && j.Metadata.Name == jobName(key, a)
}

func (j jobStatus) terminal() bool {
	for _, v := range j.Status.Conditions {
		if v.Status == "True" && (v.Type == "Failed" || v.Type == "Complete") {
			return true
		}
	}
	return false
}

func (c *jobClient) list(ctx context.Context) ([]jobStatus, error) {
	// Both containers carry the assignment. Finished Jobs awaiting TTL
	// cleanup can easily exceed the per-response limit in aggregate.
	query := url.Values{"labelSelector": {"app=" + jobLabel}, "limit": {"16"}}
	var jobs []jobStatus
	seen := make(map[string]bool)
	for {
		var page struct {
			Items    []jobStatus
			Metadata struct{ Continue string }
		}
		if err := c.request(ctx, "GET", "?"+query.Encode(), nil, &page); err != nil {
			// Never infer missing Jobs from a partial Kubernetes snapshot.
			return nil, err
		}
		jobs = append(jobs, page.Items...)
		next := page.Metadata.Continue
		if next == "" {
			return jobs, nil
		}
		if seen[next] {
			return nil, errors.New("repeated Kubernetes Job continuation token")
		}
		seen[next] = true
		query.Set("continue", next)
	}
}

func (c *jobClient) remove(ctx context.Context, name string) error {
	return c.request(ctx, "DELETE", "/"+name, map[string]string{"propagationPolicy": "Foreground"}, nil)
}

func (c *jobClient) create(ctx context.Context, a assignment, token string) error {
	return c.request(ctx, "POST", "", manifest(a, token, c.image), nil)
}

type object = map[string]any

// The relay and build share loopback only. No PID namespace, storage,
// credentials or ServiceAccount token is shared with the repository process.
func manifest(a assignment, token, image string) object {
	// Negotiate optional reporting with the Job. Old Workers reject
	// unknown progress fields, and old Jobs still report plain progress.
	assignmentJSON, _ := json.Marshal(struct {
		assignment
		TestReports bool `json:"test_reports"`
	}{a.forExecutor(), true})
	labels := map[string]string{"app": jobLabel, "project": strconv.FormatInt(a.Project, 10), "run": strconv.FormatInt(a.Run, 10), "attempt": strconv.Itoa(a.Attempt)}
	container := func(name string, uid int) object {
		env := []object{{"name": "ASSIGNMENT", "value": strings.ReplaceAll(string(assignmentJSON), "$", "$$")}}
		if name == "relay" {
			env = append(env, object{"name": "CALLBACK_TOKEN", "value": token})
		} else {
			env = append(env, object{"name": "HOME", "value": "/work"})
		}
		return object{
			"name": name, "image": image, "imagePullPolicy": "IfNotPresent",
			"command": []string{"python3", "-B", "/opt/devops/task.py", name},
			"env":     env,
			"securityContext": object{
				"runAsUser": uid, "runAsGroup": uid, "allowPrivilegeEscalation": false,
				"readOnlyRootFilesystem": true, "capabilities": object{"drop": []string{"ALL"}},
			},
			"resources": object{"requests": object{"cpu": "25m", "memory": "32Mi"}, "limits": object{"cpu": "500m", "memory": "128Mi"}},
		}
	}
	// A native sidecar is terminated by the kubelet when the build exits,
	// including on OOM or a command that exits before sending its receipt.
	relay := container("relay", 10002)
	relay["restartPolicy"] = "Always"
	build := container("build", 10001)
	build["resources"] = object{"requests": object{"cpu": "250m", "memory": "384Mi"}, "limits": object{"cpu": "3", "memory": "3Gi", "ephemeral-storage": "6Gi"}}
	build["volumeMounts"] = []object{{"name": "work", "mountPath": "/work"}, {"name": "tmp", "mountPath": "/tmp"}, {"name": "shm", "mountPath": "/dev/shm"}}
	pod := object{
		"automountServiceAccountToken": false, "enableServiceLinks": false, "restartPolicy": "Never", "terminationGracePeriodSeconds": 5,
		"securityContext": object{"runAsNonRoot": true, "fsGroup": 10001, "seccompProfile": object{"type": "RuntimeDefault"}},
		"initContainers":  []object{relay},
		"containers":      []object{build},
		"volumes": []object{
			{"name": "work", "emptyDir": object{"sizeLimit": "4Gi"}},
			{"name": "tmp", "emptyDir": object{"sizeLimit": "1Gi"}},
			{"name": "shm", "emptyDir": object{"medium": "Memory", "sizeLimit": "256Mi"}},
		},
	}
	return object{"apiVersion": "batch/v1", "kind": "Job",
		"metadata": object{"name": jobName(a.jobKey, a.Attempt), "labels": labels},
		"spec": object{"backoffLimit": 0, "activeDeadlineSeconds": 1150, "ttlSecondsAfterFinished": 300,
			"template": object{"metadata": object{"labels": labels}, "spec": pod}},
	}
}
