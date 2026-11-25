/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1

import (
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// VSCodeSpec defines the desired state of VSCode.
type VSCodeSpec struct {
	// +kubebuilder:default="docker.io/serialt/vscode:latest"
	// +kubebuilder:validation:MinLength=1
	Image string `json:"image"`
	// +kubebuilder:default=1
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=1
	Replicas *int32 `json:"replicas,omitempty"`
	// +kubebuilder:default=IfNotPresent
	ImagePullPolicy  corev1.PullPolicy             `json:"imagePullPolicy,omitempty"`
	ImagePullSecrets []corev1.LocalObjectReference `json:"imagePullSecrets,omitempty"`
	// +kubebuilder:default=80
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port int32 `json:"port"`
	// +kubebuilder:default=80
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	SvcPort int32 `json:"svcPort"`
	// +kubebuilder:default=code
	Password string `json:"password,omitempty"`
	NameOverride string `json:"nameOverride,omitempty"`
	// Domain enables the Ingress unless ingress.enabled is explicitly set to false.
	Domain             string                      `json:"domain,omitempty"`
	IngressClassName   string                      `json:"ingressClassName,omitempty"`
	Ingress            *IngressSpec                `json:"ingress,omitempty"`
	Config             map[string]string           `json:"config,omitempty"`
	ServiceType        corev1.ServiceType          `json:"serviceType,omitempty"`
	ServiceAccount     *ServiceAccountSpec         `json:"serviceAccount,omitempty"`
	PodAnnotations     map[string]string           `json:"podAnnotations,omitempty"`
	PodSecurityContext *corev1.PodSecurityContext  `json:"podSecurityContext,omitempty"`
	SecurityContext    *corev1.SecurityContext     `json:"securityContext,omitempty"`
	LivenessProbe      *corev1.Probe               `json:"livenessProbe,omitempty"`
	ReadinessProbe     *corev1.Probe               `json:"readinessProbe,omitempty"`
	Resources          corev1.ResourceRequirements `json:"resources,omitempty"`
	NodeSelector       map[string]string           `json:"nodeSelector,omitempty"`
	Tolerations        []corev1.Toleration         `json:"tolerations,omitempty"`
	Affinity           *corev1.Affinity            `json:"affinity,omitempty"`
	Persistence        *PersistenceSpec            `json:"persistence,omitempty"`
}

// IngressSpec configures an optional Kubernetes Ingress.
type IngressSpec struct {
	Enabled     *bool                     `json:"enabled,omitempty"`
	Annotations map[string]string         `json:"annotations,omitempty"`
	TLS         []networkingv1.IngressTLS `json:"tls,omitempty"`
	Hosts       []IngressHost             `json:"hosts,omitempty"`
	Path        string                    `json:"path,omitempty"`
	PathType    networkingv1.PathType     `json:"pathType,omitempty"`
}

// IngressHost defines an Ingress host and its HTTP paths.
type IngressHost struct {
	Host  string        `json:"host"`
	Paths []IngressPath `json:"paths,omitempty"`
}

// IngressPath defines an Ingress HTTP path routed to this VSCode Service.
type IngressPath struct {
	Path     string                `json:"path,omitempty"`
	PathType networkingv1.PathType `json:"pathType,omitempty"`
}

// ServiceAccountSpec configures the ServiceAccount used by the VSCode pod.
type ServiceAccountSpec struct {
	Create      *bool             `json:"create,omitempty"`
	Name        string            `json:"name,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// PersistenceSpec configures the chart's optional persistent data volume.
type PersistenceSpec struct {
	Enabled          bool                                `json:"enabled,omitempty"`
	AccessModes      []corev1.PersistentVolumeAccessMode `json:"accessModes,omitempty"`
	Annotations      map[string]string                   `json:"annotations,omitempty"`
	SelectorLabels   map[string]string                   `json:"selectorLabels,omitempty"`
	StorageClassName string                              `json:"storageClassName,omitempty"`
	MountPath        string                              `json:"mountPath,omitempty"`
	SubPath          string                              `json:"subPath,omitempty"`
	Size             string                              `json:"size,omitempty"`
}

// VSCodeStatus defines the observed state of VSCode.
type VSCodeStatus struct {
	Conditions         []metav1.Condition `json:"conditions,omitempty"`
	AvailableReplicas  int32              `json:"available_replicas,omitempty"`
	HashedPassword     string             `json:"hashedPassword,omitempty"`
	PasswordGeneration int64              `json:"passwordGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// VSCode is the Schema for the vscodes API.
type VSCode struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   VSCodeSpec   `json:"spec,omitempty"`
	Status VSCodeStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// VSCodeList contains a list of VSCode.
type VSCodeList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []VSCode `json:"items"`
}

func init() {
	SchemeBuilder.Register(&VSCode{}, &VSCodeList{})
}
