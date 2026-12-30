package quality

import (
	"devops/internal/api"
	"net/http"
)

// The run stores the immutable CI snapshot. Neither reports nor releases join
// the mutable pipeline definition to display historical names and versions.
type PipelineSnapshot struct {
	PipelineID      string `json:"pipeline_id,omitempty"`
	PipelineName    string `json:"pipeline_name,omitempty"`
	PipelineVersion string `json:"pipeline_version,omitempty"`
}

const PipelineSQL = `jsonb_build_object('pipeline_id',coalesce(b.pipeline_id::text,'default'),
    'pipeline_name',b.pipeline_name,'pipeline_version',b.pipeline_version::text)`

func LineFilter(r *http.Request, field string) (string, error) {
	values := r.URL.Query()[field]
	if len(values) == 0 {
		return "", nil
	}
	_, valid := positive(values[0])
	if len(values) != 1 || (!valid && values[0] != "default") {
		return "", api.Fail(400, "invalid_id", "资源编号格式无效")
	}
	return values[0], nil
}
