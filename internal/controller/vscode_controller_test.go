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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	webv1 "github.com/krabt/kube-op/api/v1"
)

var _ = Describe("VSCode Controller", func() {
	Context("When reconciling a resource", func() {
		const resourceName = "test-resource"

		ctx := context.Background()

		typeNamespacedName := types.NamespacedName{
			Name:      resourceName,
			Namespace: "default", // TODO(user):Modify as needed
		}
		vscode := &webv1.VSCode{}

		BeforeEach(func() {
			By("creating the custom resource for the Kind VSCode")
			err := k8sClient.Get(ctx, typeNamespacedName, vscode)
			if err != nil && errors.IsNotFound(err) {
				resource := &webv1.VSCode{
					ObjectMeta: metav1.ObjectMeta{
						Name:      resourceName,
						Namespace: "default",
					},
					Spec: webv1.VSCodeSpec{
						Image:            "code-server:test",
						Port:             3000,
						SvcPort:          8080,
						Domain:           "code.example.com",
						Config:           map[string]string{"CS_DISABLE_UPDATE_CHECK": "true"},
						Persistence: &webv1.PersistenceSpec{
							Enabled:   true,
							Size:      "5Gi",
							MountPath: "/workspace",
						},
					},
				}
				Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			}
		})

		AfterEach(func() {
			// TODO(user): Cleanup logic after each test, like removing the resource instance.
			resource := &webv1.VSCode{}
			err := k8sClient.Get(ctx, typeNamespacedName, resource)
			Expect(err).NotTo(HaveOccurred())

			By("Cleanup the specific resource instance VSCode")
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})
		It("should successfully reconcile the resource", func() {
			By("Reconciling the created resource")
			controllerReconciler := &VSCodeReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())

			deployment := &appsv1.Deployment{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
			Expect(*deployment.Spec.Replicas).To(Equal(int32(1)))
			Expect(deployment.Spec.Template.Spec.Containers[0].Name).To(Equal("vscode"))
			Expect(deployment.Spec.Template.Spec.Containers[0].Image).To(Equal("code-server:test"))
			Expect(deployment.Spec.Template.Spec.Containers[0].Ports[0].ContainerPort).To(Equal(int32(3000)))
			Expect(deployment.Spec.Template.Spec.Containers[0].VolumeMounts[0].MountPath).To(Equal("/workspace"))

			service := &corev1.Service{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, service)).To(Succeed())
			Expect(service.Spec.Ports[0].Port).To(Equal(int32(8080)))

			configMap := &corev1.ConfigMap{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, configMap)).To(Succeed())
			Expect(configMap.Data).To(HaveKeyWithValue("CS_DISABLE_UPDATE_CHECK", "true"))
			Expect(configMap.Data["HASHED_PASSWORD"]).To(HavePrefix("$argon2i$v=19$m=4096,t=3,p=1$"))
			generatedPasswordHash := configMap.Data["HASHED_PASSWORD"]
			_, err = controllerReconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).NotTo(HaveOccurred())
			Expect(k8sClient.Get(ctx, typeNamespacedName, configMap)).To(Succeed())
			Expect(configMap.Data["HASHED_PASSWORD"]).To(Equal(generatedPasswordHash))

			claim := &corev1.PersistentVolumeClaim{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, claim)).To(Succeed())
			Expect(claim.Spec.Resources.Requests.Storage().String()).To(Equal("5Gi"))

			ingress := &networkingv1.Ingress{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, ingress)).To(Succeed())
			Expect(ingress.Spec.Rules[0].Host).To(Equal("code.example.com"))
			Expect(ingress.Spec.IngressClassName).To(BeNil())

			Expect(k8sClient.Get(ctx, typeNamespacedName, vscode)).To(Succeed())
			zero := int32(0)
			vscode.Spec.Replicas = &zero
			vscode.Spec.NameOverride = "editor"
			vscode.Spec.Domain = ""
			vscode.Spec.Config["HASHED_PASSWORD"] = "$argon2i$provided"
			Expect(k8sClient.Update(ctx, vscode)).To(Succeed())
			_, err = controllerReconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).NotTo(HaveOccurred())
			Expect(k8sClient.Get(ctx, typeNamespacedName, deployment)).To(Succeed())
			Expect(*deployment.Spec.Replicas).To(BeZero())
			Expect(deployment.Spec.Template.Spec.Containers[0].Name).To(Equal("editor"))
			Expect(k8sClient.Get(ctx, typeNamespacedName, ingress)).To(Satisfy(errors.IsNotFound))
			Expect(k8sClient.Get(ctx, typeNamespacedName, configMap)).To(Succeed())
			Expect(configMap.Data).To(HaveKeyWithValue("HASHED_PASSWORD", "$argon2i$provided"))
			Expect(k8sClient.Get(ctx, typeNamespacedName, vscode)).To(Succeed())
			Expect(vscode.Status.HashedPassword).To(BeEmpty())
		})
	})
})
