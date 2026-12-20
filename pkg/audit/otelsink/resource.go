package otelsink

import (
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
)

// resourceOf builds a resource from semconv attribute values. It carries no
// schema URL, since merging two different ones stops the provider building.
func resourceOf(attrs []any) *resource.Resource {
	kvs := make([]attribute.KeyValue, 0, len(attrs))
	for _, a := range attrs {
		if kv, ok := a.(attribute.KeyValue); ok {
			kvs = append(kvs, kv)
		}
	}
	return resource.NewSchemaless(kvs...)
}
