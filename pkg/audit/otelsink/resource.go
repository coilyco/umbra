package otelsink

import (
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
)

// resourceOf builds a resource from semconv attribute values, keeping the
// variadic any-typed call in NewProvider off the semconv import surface. It
// carries no schema URL: resource.Default() carries the SDK's own, and merging
// two different ones is an error that would stop the provider building.
func resourceOf(attrs []any) *resource.Resource {
	kvs := make([]attribute.KeyValue, 0, len(attrs))
	for _, a := range attrs {
		if kv, ok := a.(attribute.KeyValue); ok {
			kvs = append(kvs, kv)
		}
	}
	return resource.NewSchemaless(kvs...)
}
