package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

type ReleasePolicySpec struct {
	// Deployment that receives the new versions, in the same namespace.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`
	Deployment string `json:"deployment"`

	// StatefulSets that the application needs. When one is not available, the version is not to blame.
	// +kubebuilder:validation:MaxItems=10
	// +kubebuilder:validation:items:MinLength=1
	// +optional
	DependsOn []string `json:"dependsOn,omitempty"`

	// +kubebuilder:default={}
	// +optional
	Limits Limits `json:"limits,omitzero"`

	// +kubebuilder:default={}
	// +optional
	Measurements Measurements `json:"measurements,omitzero"`

	// Without it, a rejected version waits for a person.
	// +optional
	Rollback *RollbackPolicy `json:"rollback,omitempty"`
}

type RollbackPolicy struct {
	// File of the Git repository with the line "image:" of this application.
	// +kubebuilder:validation:MaxLength=200
	// +kubebuilder:validation:Pattern=`^environments/[a-z0-9-]+(/[a-z0-9-]+)*\.yaml$`
	File string `json:"file"`
}

// +kubebuilder:validation:XValidation:rule="!has(self.warmUpSeconds) || !has(self.observeSeconds) || self.warmUpSeconds + 30 <= self.observeSeconds",message="observeSeconds must be at least 30 seconds longer than warmUpSeconds"
// +kubebuilder:validation:XValidation:rule="!has(self.evidenceSeconds) || !has(self.observeSeconds) || self.evidenceSeconds >= self.observeSeconds",message="evidenceSeconds cannot be shorter than observeSeconds"
type Limits struct {
	// +kubebuilder:default=5
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=99
	ErrorPercent int32 `json:"errorPercent,omitempty"`

	// +kubebuilder:default=500
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=60000
	SlowMilliseconds int32 `json:"slowMilliseconds,omitempty"`

	// +kubebuilder:default=50
	// +kubebuilder:validation:Minimum=1
	MinimumRequests int32 `json:"minimumRequests,omitempty"`

	// +kubebuilder:default=120
	// +kubebuilder:validation:Minimum=60
	// +kubebuilder:validation:Maximum=3600
	ObserveSeconds int32 `json:"observeSeconds,omitempty"`

	// +kubebuilder:default=180
	// +kubebuilder:validation:Minimum=30
	// +kubebuilder:validation:Maximum=3600
	ReadySeconds int32 `json:"readySeconds,omitempty"`

	// +kubebuilder:default=300
	// +kubebuilder:validation:Minimum=60
	// +kubebuilder:validation:Maximum=7200
	EvidenceSeconds int32 `json:"evidenceSeconds,omitempty"`

	// +kubebuilder:default=30
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=600
	// +optional
	WarmUpSeconds int32 `json:"warmUpSeconds"`
}

type Measurements struct {
	// +kubebuilder:default=http_requests_total
	// +kubebuilder:validation:Pattern=`^[a-zA-Z_:][a-zA-Z0-9_:]*$`
	Requests string `json:"requests,omitempty"`

	// +kubebuilder:default=status
	// +kubebuilder:validation:Pattern=`^[a-zA-Z_][a-zA-Z0-9_]*$`
	StatusLabel string `json:"statusLabel,omitempty"`

	// +kubebuilder:default=http_request_duration_seconds_bucket
	// +kubebuilder:validation:Pattern=`^[a-zA-Z_:][a-zA-Z0-9_:]*_bucket$`
	Duration string `json:"duration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:categories=sternway
// +kubebuilder:printcolumn:name="Deployment",type=string,JSONPath=`.spec.deployment`
// +kubebuilder:printcolumn:name="Errors %",type=integer,JSONPath=`.spec.limits.errorPercent`
// +kubebuilder:printcolumn:name="Slow ms",type=integer,JSONPath=`.spec.limits.slowMilliseconds`
// +kubebuilder:printcolumn:name="Returns in",type=string,JSONPath=`.spec.rollback.file`
// +kubebuilder:printcolumn:name="Observe s",type=integer,JSONPath=`.spec.limits.observeSeconds`
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 63",message="the name of a policy can have at most 63 characters"
type ReleasePolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              ReleasePolicySpec `json:"spec"`
}

// +kubebuilder:object:root=true
type ReleasePolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ReleasePolicy `json:"items"`
}
