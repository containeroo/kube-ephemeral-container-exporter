/*
Copyright 2026 containeroo.ch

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
	"fmt"
	"testing"

	"github.com/containeroo/kube-ephemeral-container-exporter/internal/metrics"
	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestPodReconcilerReconcile(t *testing.T) {
	t.Parallel()
	logger := logr.Discard()

	t.Run("pod not found", func(t *testing.T) {
		t.Parallel()

		kubeClient := &podClient{}

		promReg := prometheus.NewRegistry()
		metricsReg := metrics.NewRegistry(promReg)

		reconciler := &PodReconciler{
			KubeClient: kubeClient,
			Logger:     &logger,
			Metrics:    metricsReg,
		}

		req := ctrl.Request{
			NamespacedName: types.NamespacedName{
				Namespace: "test-namespace",
				Name:      "missing-pod",
			},
		}

		err := kubeClient.Get(t.Context(), req.NamespacedName, &corev1.Pod{})
		require.True(t, apierrors.IsNotFound(err))

		result, err := reconciler.Reconcile(t.Context(), req)
		require.NoError(t, err)
		assert.Equal(t, ctrl.Result{}, result)
	})

	t.Run("successful reconcile updates attached and running metrics", func(t *testing.T) {
		t.Parallel()

		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "test-pod",
				Namespace: "test-namespace",
				OwnerReferences: []metav1.OwnerReference{
					{
						APIVersion: "apps/v1",
						Kind:       "ReplicaSet",
						Name:       "test-rs",
						Controller: new(true),
					},
				},
			},
			Spec: corev1.PodSpec{
				NodeName: "node-a",
				EphemeralContainers: []corev1.EphemeralContainer{
					{
						EphemeralContainerCommon: corev1.EphemeralContainerCommon{
							Name:  "debugger",
							Image: "busybox:latest",
						},
					},
				},
			},
			Status: corev1.PodStatus{
				EphemeralContainerStatuses: []corev1.ContainerStatus{
					{
						Name: "debugger",
						State: corev1.ContainerState{
							Running: &corev1.ContainerStateRunning{},
						},
					},
				},
			},
		}

		kubeClient := &podClient{pod: pod}

		promReg := prometheus.NewRegistry()
		metricsReg := metrics.NewRegistry(promReg)

		reconciler := &PodReconciler{
			KubeClient: kubeClient,
			Logger:     &logger,
			Metrics:    metricsReg,
		}

		req := ctrl.Request{
			NamespacedName: types.NamespacedName{
				Namespace: "test-namespace",
				Name:      "test-pod",
			},
		}

		result, err := reconciler.Reconcile(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, ctrl.Result{}, result)

		require.Equal(t, float64(1), testutil.ToFloat64(
			metricsReg.PodPresent().WithLabelValues("test-namespace", "test-pod", "node-a", "ReplicaSet", "test-rs"),
		))
		require.Equal(t, float64(1), testutil.ToFloat64(
			metricsReg.PodCount().WithLabelValues("test-namespace", "test-pod", "node-a", "ReplicaSet", "test-rs"),
		))
		require.Equal(t, float64(1), testutil.ToFloat64(
			metricsReg.PodRunningPresent().WithLabelValues("test-namespace", "test-pod", "node-a", "ReplicaSet", "test-rs"),
		))
		require.Equal(t, float64(1), testutil.ToFloat64(
			metricsReg.PodRunningCount().WithLabelValues("test-namespace", "test-pod", "node-a", "ReplicaSet", "test-rs"),
		))
		require.Equal(t, float64(1), testutil.ToFloat64(
			metricsReg.ContainerRunning().WithLabelValues("test-namespace", "test-pod", "debugger"),
		))
	})

	t.Run("reconcile plain pod writes zero attached and running metrics", func(t *testing.T) {
		t.Parallel()

		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "plain-pod",
				Namespace: "test-namespace",
			},
			Spec: corev1.PodSpec{
				NodeName: "node-a",
			},
		}

		kubeClient := &podClient{pod: pod}

		promReg := prometheus.NewRegistry()
		metricsReg := metrics.NewRegistry(promReg)

		reconciler := &PodReconciler{
			KubeClient: kubeClient,
			Logger:     &logger,
			Metrics:    metricsReg,
		}

		req := ctrl.Request{
			NamespacedName: types.NamespacedName{
				Namespace: "test-namespace",
				Name:      "plain-pod",
			},
		}

		result, err := reconciler.Reconcile(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, ctrl.Result{}, result)

		got := &corev1.Pod{}
		err = kubeClient.Get(context.Background(), types.NamespacedName{
			Namespace: "test-namespace",
			Name:      "plain-pod",
		}, got)
		require.NoError(t, err)
		assert.Equal(t, "plain-pod", got.Name)

		require.Equal(t, float64(0), testutil.ToFloat64(
			metricsReg.PodPresent().WithLabelValues("test-namespace", "plain-pod", "node-a", "", ""),
		))
		require.Equal(t, float64(0), testutil.ToFloat64(
			metricsReg.PodCount().WithLabelValues("test-namespace", "plain-pod", "node-a", "", ""),
		))
		require.Equal(t, float64(0), testutil.ToFloat64(
			metricsReg.PodRunningPresent().WithLabelValues("test-namespace", "plain-pod", "node-a", "", ""),
		))
		require.Equal(t, float64(0), testutil.ToFloat64(
			metricsReg.PodRunningCount().WithLabelValues("test-namespace", "plain-pod", "node-a", "", ""),
		))
	})
}

func TestPodReconcilerSetupWithManager(t *testing.T) {
	t.Skip("SetupWithManager is usually covered indirectly; skip unless you want an envtest-based manager test")
}

// podClient serves a single Pod for reconciler tests.
type podClient struct {
	client.Client
	pod *corev1.Pod
}

// Get copies the matching Pod or returns a Kubernetes not-found error.
func (c *podClient) Get(_ context.Context, key client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
	if c.pod == nil || client.ObjectKeyFromObject(c.pod) != key {
		return apierrors.NewNotFound(corev1.Resource("pods"), key.Name)
	}

	pod, ok := obj.(*corev1.Pod)
	if !ok {
		return fmt.Errorf("expected *corev1.Pod, got %T", obj)
	}

	c.pod.DeepCopyInto(pod)
	return nil
}
