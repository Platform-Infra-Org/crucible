package labs

import (
	"k8s.io/apimachinery/pkg/api/resource"

	"crucible/internal/content"
)

// Resources is the size of a hosted lab: what its namespace quota allows (spec 2026-12-01 §9).
type Resources struct {
	CPU, Memory, CPULimit, MemoryLimit, Storage resource.Quantity
	Pods                                        int64
}

// DefaultResources is the size of a lab that sets none.
func DefaultResources() Resources {
	d := func(k string) resource.Quantity { return resource.MustParse(content.DefaultLabResources[k]) }
	return Resources{CPU: d("cpu"), Memory: d("memory"), CPULimit: d("cpu_limit"), MemoryLimit: d("memory_limit"), Storage: d("storage"), Pods: content.DefaultLabPods}
}

// ResourcesOf is the lab's chosen size; anything it leaves out takes the default. Lint has checked the values; an
// unparsable one falls back to the default.
func ResourcesOf(lab *content.Lab) Resources {
	r := DefaultResources()
	if lab == nil || lab.Cluster == nil || lab.Cluster.Resources == nil {
		return r
	}
	c := lab.Cluster.Resources
	for _, f := range []struct {
		v   string
		dst *resource.Quantity
	}{{c.CPU, &r.CPU}, {c.Memory, &r.Memory}, {c.CPULimit, &r.CPULimit}, {c.MemoryLimit, &r.MemoryLimit}, {c.Storage, &r.Storage}} {
		if q, err := resource.ParseQuantity(f.v); err == nil && f.v != "" {
			*f.dst = q
		}
	}
	if c.Pods != nil {
		r.Pods = int64(*c.Pods)
	}
	return r
}
