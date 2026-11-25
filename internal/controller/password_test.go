package controller

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	webv1 "github.com/krabt/kube-op/api/v1"
)

func TestGenerateArgon2iHash(t *testing.T) {
	const password = "code"
	encoded, err := generateArgon2iHash(password)
	if err != nil {
		t.Fatal(err)
	}

	assertArgon2iHash(t, password, encoded)
}

func TestConfigMapUsesProvidedHash(t *testing.T) {
	const provided = "$argon2i$pre-hashed-value"
	instance := &webv1.VSCode{
		Spec:   webv1.VSCodeSpec{Config: map[string]string{"HASHED_PASSWORD": provided}},
		Status: webv1.VSCodeStatus{HashedPassword: "$argon2i$generated-value"},
	}
	if got := configMapData(instance)["HASHED_PASSWORD"]; got != provided {
		t.Fatalf("HASHED_PASSWORD = %q, want provided value %q", got, provided)
	}
}

func TestEnsureHashedPasswordUsesSpecPassword(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := webv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	instance := &webv1.VSCode{
		ObjectMeta: metav1.ObjectMeta{Name: "vscode", Namespace: "default", Generation: 1},
		Spec:       webv1.VSCodeSpec{Password: "custom-password"},
	}
	kubeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&webv1.VSCode{}).
		WithObjects(instance).
		Build()
	reconciler := &VSCodeReconciler{Client: kubeClient}
	if err := reconciler.ensureHashedPassword(context.Background(), instance); err != nil {
		t.Fatal(err)
	}
	generated := instance.Status.HashedPassword
	assertArgon2iHash(t, "custom-password", generated)

	if err := reconciler.ensureHashedPassword(context.Background(), instance); err != nil {
		t.Fatal(err)
	}
	if instance.Status.HashedPassword != generated {
		t.Fatal("password hash changed without a spec generation change")
	}
}

func assertArgon2iHash(t *testing.T, password, encoded string) {
	t.Helper()
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2i" || parts[2] != "v=19" || parts[3] != "m=4096,t=3,p=1" {
		t.Fatalf("unexpected Argon2i encoding: %q", encoded)
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		t.Fatalf("decode salt: %v", err)
	}
	got, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		t.Fatalf("decode hash: %v", err)
	}
	want := argon2.Key([]byte(password), salt, argon2Iterations, argon2Memory, argon2Threads, argon2KeyLength)
	if !hmac.Equal(got, want) {
		t.Fatal("generated Argon2i hash does not match the input password")
	}
}
