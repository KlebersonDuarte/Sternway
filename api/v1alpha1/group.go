//go:generate go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.23.0 object crd paths=. output:crd:dir=../../charts/sternway/crds

// +kubebuilder:object:generate=true
// +groupName=sternway.internal
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var GroupVersion = schema.GroupVersion{Group: "sternway.internal", Version: "v1alpha1"}

func AddToScheme(scheme *runtime.Scheme) error {
	scheme.AddKnownTypes(GroupVersion, &ReleasePolicy{}, &ReleasePolicyList{}, &ReleaseCheck{}, &ReleaseCheckList{})
	metav1.AddToGroupVersion(scheme, GroupVersion)
	return nil
}
