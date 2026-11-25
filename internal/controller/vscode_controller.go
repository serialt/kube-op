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

package controller

import (
	"context"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"reflect"

	"golang.org/x/crypto/argon2"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	webv1 "github.com/krabt/kube-op/api/v1"
)

const (
	configChecksumAnnotation = "checksum/config"
	defaultPassword          = "code"
	argon2Memory             = 4096
	argon2Iterations         = 3
	argon2Threads            = 1
	argon2KeyLength          = 32
)

// VSCodeReconciler reconciles a VSCode object and its chart-equivalent resources.
type VSCodeReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=web.imau.cc,resources=vscodes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=web.imau.cc,resources=vscodes/status,verbs=get;update;patch
// +kubebuilder:rbac:groups="",resources=configmaps;persistentvolumeclaims;services;serviceaccounts,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="apps",resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="networking.k8s.io",resources=ingresses,verbs=get;list;watch;create;update;patch;delete

func (r *VSCodeReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)
	vscode := &webv1.VSCode{}
	if err := r.Get(ctx, req.NamespacedName, vscode); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if !vscode.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	if err := r.ensureHashedPassword(ctx, vscode); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.reconcileConfigMap(ctx, vscode); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.reconcileServiceAccount(ctx, vscode); err != nil {
		return ctrl.Result{}, err
	}
	deployment, err := r.reconcileDeployment(ctx, vscode)
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := r.reconcileService(ctx, vscode); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.reconcilePersistence(ctx, vscode); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.reconcileIngress(ctx, vscode); err != nil {
		return ctrl.Result{}, err
	}

	if err := r.updateStatus(ctx, vscode, deployment); err != nil {
		logger.Error(err, "unable to update VSCode status")
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func (r *VSCodeReconciler) reconcileConfigMap(ctx context.Context, vscode *webv1.VSCode) error {
	object := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: vscode.Name, Namespace: vscode.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, object, func() error {
		object.Labels = resourceLabels(vscode)
		object.Data = configMapData(vscode)
		return controllerutil.SetControllerReference(vscode, object, r.Scheme)
	})
	return err
}

func (r *VSCodeReconciler) reconcileServiceAccount(ctx context.Context, vscode *webv1.VSCode) error {
	config := vscode.Spec.ServiceAccount
	create := config == nil || config.Create == nil || *config.Create
	if !create {
		return r.deleteOwned(ctx, &corev1.ServiceAccount{}, types.NamespacedName{
			Name: serviceAccountName(vscode), Namespace: vscode.Namespace,
		}, vscode)
	}

	object := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
		Name: serviceAccountName(vscode), Namespace: vscode.Namespace,
	}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, object, func() error {
		object.Labels = resourceLabels(vscode)
		object.Annotations = map[string]string(nil)
		if config != nil {
			object.Annotations = copyStringMap(config.Annotations)
		}
		return controllerutil.SetControllerReference(vscode, object, r.Scheme)
	})
	return err
}

func (r *VSCodeReconciler) reconcileDeployment(ctx context.Context, vscode *webv1.VSCode) (*appsv1.Deployment, error) {
	replicas := int32(1)
	if vscode.Spec.Replicas != nil {
		replicas = *vscode.Spec.Replicas
	}
	port := vscode.Spec.Port
	if port == 0 {
		port = 80
	}
	image := vscode.Spec.Image
	if image == "" {
		image = "docker.io/serialt/vscode:latest"
	}
	pullPolicy := vscode.Spec.ImagePullPolicy
	if pullPolicy == "" {
		pullPolicy = corev1.PullIfNotPresent
	}
	probe := func(custom *corev1.Probe) *corev1.Probe {
		if custom != nil {
			return custom.DeepCopy()
		}
		return &corev1.Probe{
			ProbeHandler:        corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/", Port: intstr.FromString("http")}},
			InitialDelaySeconds: 10,
			PeriodSeconds:       10,
			TimeoutSeconds:      3,
			FailureThreshold:    3,
		}
	}
	hash, err := configChecksum(vscode)
	if err != nil {
		return nil, err
	}

	object := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: vscode.Name, Namespace: vscode.Namespace}}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, object, func() error {
		object.Labels = resourceLabels(vscode)
		object.Spec.Selector = &metav1.LabelSelector{MatchLabels: selectorLabels(vscode)}
		object.Spec.Replicas = ptr.To(replicas)
		object.Spec.Template.ObjectMeta.Labels = selectorLabels(vscode)
		annotations := copyStringMap(vscode.Spec.PodAnnotations)
		if annotations == nil {
			annotations = make(map[string]string, 1)
		}
		annotations[configChecksumAnnotation] = hash
		object.Spec.Template.ObjectMeta.Annotations = annotations
		object.Spec.Template.Spec = corev1.PodSpec{
			ImagePullSecrets:   append([]corev1.LocalObjectReference(nil), vscode.Spec.ImagePullSecrets...),
			ServiceAccountName: serviceAccountName(vscode),
			SecurityContext:    vscode.Spec.PodSecurityContext.DeepCopy(),
			NodeSelector:       copyStringMap(vscode.Spec.NodeSelector),
			Affinity:           vscode.Spec.Affinity.DeepCopy(),
			Tolerations:        append([]corev1.Toleration(nil), vscode.Spec.Tolerations...),
			Containers: []corev1.Container{{
				Name:            applicationName(vscode),
				Image:           image,
				ImagePullPolicy: pullPolicy,
				SecurityContext: vscode.Spec.SecurityContext.DeepCopy(),
				Ports:           []corev1.ContainerPort{{Name: "http", ContainerPort: port, Protocol: corev1.ProtocolTCP}},
				EnvFrom:         []corev1.EnvFromSource{{ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: vscode.Name}}}},
				LivenessProbe:   probe(vscode.Spec.LivenessProbe),
				ReadinessProbe:  probe(vscode.Spec.ReadinessProbe),
				Resources:       *vscode.Spec.Resources.DeepCopy(),
			}},
		}
		if vscode.Spec.Persistence != nil && vscode.Spec.Persistence.Enabled {
			mountPath := vscode.Spec.Persistence.MountPath
			if mountPath == "" {
				mountPath = "/data"
			}
			object.Spec.Template.Spec.Containers[0].VolumeMounts = []corev1.VolumeMount{{
				Name: "storage-volume", MountPath: mountPath, SubPath: vscode.Spec.Persistence.SubPath,
			}}
			object.Spec.Template.Spec.Volumes = []corev1.Volume{{Name: "storage-volume", VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: vscode.Name},
			}}}
		}
		return controllerutil.SetControllerReference(vscode, object, r.Scheme)
	})
	return object, err
}

func (r *VSCodeReconciler) reconcileService(ctx context.Context, vscode *webv1.VSCode) error {
	port := vscode.Spec.SvcPort
	if port == 0 {
		port = 80
	}
	object := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: vscode.Name, Namespace: vscode.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, object, func() error {
		object.Labels = resourceLabels(vscode)
		serviceType := vscode.Spec.ServiceType
		if serviceType == "" {
			serviceType = corev1.ServiceTypeClusterIP
		}
		ports := []corev1.ServicePort{{Name: "http", Port: port, TargetPort: intstr.FromString("http"), Protocol: corev1.ProtocolTCP}}
		if serviceType == corev1.ServiceTypeNodePort || serviceType == corev1.ServiceTypeLoadBalancer {
			for i := range ports {
				for _, oldPort := range object.Spec.Ports {
					if oldPort.Name == ports[i].Name {
						ports[i].NodePort = oldPort.NodePort
						break
					}
				}
			}
		}
		object.Spec = corev1.ServiceSpec{
			Type:                serviceType,
			ClusterIP:           object.Spec.ClusterIP,
			ClusterIPs:          append([]string(nil), object.Spec.ClusterIPs...),
			IPFamilies:          append([]corev1.IPFamily(nil), object.Spec.IPFamilies...),
			IPFamilyPolicy:      object.Spec.IPFamilyPolicy,
			HealthCheckNodePort: object.Spec.HealthCheckNodePort,
			Ports:               ports,
			Selector:            selectorLabels(vscode),
		}
		return controllerutil.SetControllerReference(vscode, object, r.Scheme)
	})
	return err
}

func (r *VSCodeReconciler) reconcilePersistence(ctx context.Context, vscode *webv1.VSCode) error {
	config := vscode.Spec.Persistence
	if config == nil || !config.Enabled {
		return r.deleteOwned(ctx, &corev1.PersistentVolumeClaim{}, types.NamespacedName{Name: vscode.Name, Namespace: vscode.Namespace}, vscode)
	}
	size := config.Size
	if size == "" {
		size = "2Gi"
	}
	storage, err := resource.ParseQuantity(size)
	if err != nil {
		return fmt.Errorf("invalid spec.persistence.size %q: %w", size, err)
	}
	accessModes := config.AccessModes
	if len(accessModes) == 0 {
		accessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}
	}
	object := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: vscode.Name, Namespace: vscode.Namespace}}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, object, func() error {
		storageClassName := object.Spec.StorageClassName
		object.Labels = resourceLabels(vscode)
		object.Annotations = copyStringMap(config.Annotations)
		object.Spec = corev1.PersistentVolumeClaimSpec{
			AccessModes: append([]corev1.PersistentVolumeAccessMode(nil), accessModes...),
			VolumeName:  object.Spec.VolumeName,
			VolumeMode:  object.Spec.VolumeMode,
			Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{
				corev1.ResourceStorage: storage,
			}},
		}
		if config.StorageClassName != "" {
			object.Spec.StorageClassName = ptr.To(config.StorageClassName)
		} else {
			object.Spec.StorageClassName = storageClassName
		}
		if len(config.SelectorLabels) > 0 {
			object.Spec.Selector = &metav1.LabelSelector{MatchLabels: copyStringMap(config.SelectorLabels)}
		}
		return controllerutil.SetControllerReference(vscode, object, r.Scheme)
	})
	return err
}

func (r *VSCodeReconciler) reconcileIngress(ctx context.Context, vscode *webv1.VSCode) error {
	config := vscode.Spec.Ingress
	enabled := vscode.Spec.Domain != "" || (config != nil && len(config.Hosts) > 0)
	if config != nil && config.Enabled != nil {
		enabled = *config.Enabled
	}
	if !enabled {
		return r.deleteOwned(ctx, &networkingv1.Ingress{}, types.NamespacedName{Name: vscode.Name, Namespace: vscode.Namespace}, vscode)
	}
	annotations := map[string]string(nil)
	var tls []networkingv1.IngressTLS
	hosts := []webv1.IngressHost(nil)
	if config != nil {
		annotations = copyStringMap(config.Annotations)
		hosts = append(hosts, config.Hosts...)
		tls = make([]networkingv1.IngressTLS, len(config.TLS))
		for i := range config.TLS {
			config.TLS[i].DeepCopyInto(&tls[i])
		}
	}
	if len(hosts) == 0 && vscode.Spec.Domain != "" {
		hosts = []webv1.IngressHost{{Host: vscode.Spec.Domain}}
	}
	if len(hosts) == 0 {
		return fmt.Errorf("spec.domain or spec.ingress.hosts must be set when ingress is enabled")
	}
	for i := range tls {
		if len(tls[i].Hosts) == 0 {
			for _, host := range hosts {
				tls[i].Hosts = append(tls[i].Hosts, host.Host)
			}
		}
	}
	className := vscode.Spec.IngressClassName
	object := &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: vscode.Name, Namespace: vscode.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, object, func() error {
		object.Labels = resourceLabels(vscode)
		object.Annotations = annotations
		rules := make([]networkingv1.IngressRule, 0, len(hosts))
		for _, host := range hosts {
			paths := host.Paths
			if len(paths) == 0 {
				paths = []webv1.IngressPath{{Path: configPath(config), PathType: configPathType(config)}}
			}
			httpPaths := make([]networkingv1.HTTPIngressPath, 0, len(paths))
			for _, configuredPath := range paths {
				path := configuredPath.Path
				if path == "" {
					path = "/"
				}
				pathType := configuredPath.PathType
				if pathType == "" {
					pathType = networkingv1.PathTypeImplementationSpecific
				}
				httpPaths = append(httpPaths, networkingv1.HTTPIngressPath{
					Path: path, PathType: &pathType,
					Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
						Name: vscode.Name, Port: networkingv1.ServiceBackendPort{Number: servicePort(vscode)},
					}},
				})
			}
			rules = append(rules, networkingv1.IngressRule{
				Host: host.Host,
				IngressRuleValue: networkingv1.IngressRuleValue{
					HTTP: &networkingv1.HTTPIngressRuleValue{Paths: httpPaths},
				},
			})
		}
		object.Spec = networkingv1.IngressSpec{
			IngressClassName: optionalString(className),
			TLS:              tls,
			Rules:            rules,
		}
		return controllerutil.SetControllerReference(vscode, object, r.Scheme)
	})
	return err
}

func configPath(config *webv1.IngressSpec) string {
	if config != nil && config.Path != "" {
		return config.Path
	}
	return "/"
}

func configPathType(config *webv1.IngressSpec) networkingv1.PathType {
	if config != nil && config.PathType != "" {
		return config.PathType
	}
	return networkingv1.PathTypeImplementationSpecific
}

func (r *VSCodeReconciler) deleteOwned(ctx context.Context, object client.Object, key types.NamespacedName, vscode *webv1.VSCode) error {
	if err := r.Get(ctx, key, object); err != nil {
		return client.IgnoreNotFound(err)
	}
	owner := metav1.GetControllerOf(object)
	if owner == nil || owner.UID != vscode.UID || owner.Name != vscode.Name {
		return nil
	}
	if err := r.Delete(ctx, object); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

func (r *VSCodeReconciler) updateStatus(ctx context.Context, vscode *webv1.VSCode, deployment *appsv1.Deployment) error {
	desired := int32(1)
	if vscode.Spec.Replicas != nil {
		desired = *vscode.Spec.Replicas
	}
	updated := vscode.DeepCopy()
	updated.Status.AvailableReplicas = deployment.Status.AvailableReplicas
	status := metav1.ConditionFalse
	reason, message := "ReplicasUnavailable", fmt.Sprintf("%d of %d replicas are available", deployment.Status.AvailableReplicas, desired)
	if deployment.Status.AvailableReplicas >= desired {
		status = metav1.ConditionTrue
		reason, message = "ReplicasAvailable", "all desired replicas are available"
	}
	meta.SetStatusCondition(&updated.Status.Conditions, metav1.Condition{
		Type: "Available", Status: status, ObservedGeneration: vscode.Generation,
		Reason: reason, Message: message,
	})
	if reflect.DeepEqual(vscode.Status, updated.Status) {
		return nil
	}
	vscode.Status = updated.Status
	return r.Status().Update(ctx, vscode)
}

func resourceLabels(vscode *webv1.VSCode) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":       applicationName(vscode),
		"app.kubernetes.io/instance":   vscode.Name,
		"app.kubernetes.io/managed-by": "kube-op",
	}
}

func selectorLabels(vscode *webv1.VSCode) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":     applicationName(vscode),
		"app.kubernetes.io/instance": vscode.Name,
	}
}

func serviceAccountName(vscode *webv1.VSCode) string {
	if vscode.Spec.ServiceAccount != nil {
		if vscode.Spec.ServiceAccount.Name != "" {
			return vscode.Spec.ServiceAccount.Name
		}
		if vscode.Spec.ServiceAccount.Create != nil && !*vscode.Spec.ServiceAccount.Create {
			return "default"
		}
	}
	return vscode.Name
}

func servicePort(vscode *webv1.VSCode) int32 {
	if vscode.Spec.SvcPort == 0 {
		return 80
	}
	return vscode.Spec.SvcPort
}

func applicationName(vscode *webv1.VSCode) string {
	if vscode.Spec.NameOverride != "" {
		return vscode.Spec.NameOverride
	}
	return "vscode"
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return ptr.To(value)
}

func copyStringMap(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	result := make(map[string]string, len(values))
	for key, value := range values {
		result[key] = value
	}
	return result
}

func configChecksum(vscode *webv1.VSCode) (string, error) {
	data, err := json.Marshal(configMapData(vscode))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func configMapData(vscode *webv1.VSCode) map[string]string {
	data := copyStringMap(vscode.Spec.Config)
	if data == nil {
		data = make(map[string]string, 1)
	}
	if data["HASHED_PASSWORD"] == "" {
		data["HASHED_PASSWORD"] = vscode.Status.HashedPassword
	}
	return data
}

func (r *VSCodeReconciler) ensureHashedPassword(ctx context.Context, vscode *webv1.VSCode) error {
	if vscode.Spec.Config["HASHED_PASSWORD"] != "" {
		if vscode.Status.HashedPassword != "" || vscode.Status.PasswordGeneration != 0 {
			vscode.Status.HashedPassword = ""
			vscode.Status.PasswordGeneration = 0
			return r.Status().Update(ctx, vscode)
		}
		return nil
	}
	if vscode.Status.HashedPassword != "" && vscode.Status.PasswordGeneration == vscode.Generation {
		return nil
	}
	password := vscode.Spec.Password
	if password == "" {
		password = defaultPassword
	}
	hash, err := generateArgon2iHash(password)
	if err != nil {
		return err
	}
	vscode.Status.HashedPassword = hash
	vscode.Status.PasswordGeneration = vscode.Generation
	return r.Status().Update(ctx, vscode)
}

func generateArgon2iHash(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := io.ReadFull(cryptorand.Reader, salt); err != nil {
		return "", fmt.Errorf("generate password hash salt: %w", err)
	}
	hash := argon2.Key([]byte(password), salt, argon2Iterations, argon2Memory, argon2Threads, argon2KeyLength)
	return fmt.Sprintf(
		"$argon2i$v=19$m=%d,t=%d,p=%d$%s$%s",
		argon2Memory,
		argon2Iterations,
		argon2Threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *VSCodeReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&webv1.VSCode{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&corev1.ConfigMap{}).
		Owns(&corev1.PersistentVolumeClaim{}).
		Owns(&corev1.ServiceAccount{}).
		Owns(&networkingv1.Ingress{}).
		Named("vscode").
		Complete(r)
}
