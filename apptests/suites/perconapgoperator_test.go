package suites

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	fluxhelmv2 "github.com/fluxcd/helm-controller/api/v2"
	apimeta "github.com/fluxcd/pkg/apis/meta"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	k8smeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrlClient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/nutanix-cloud-native/nkp-partner-catalog/apptests/catalog"
)

const (
	pgOperatorAppName = "percona-pg-operator"

	// pgOperatorDeploymentName is the operator Deployment that the pg-operator chart creates.
	pgOperatorDeploymentName = "percona-pg-operator"

	// pgClusterCRDName is the CRD that percona-pg-db needs to create its cluster.
	pgClusterCRDName = "perconapgclusters.pgv2.percona.com"

	// pgOperatorClusterRoleName is the ClusterRole the chart creates in cluster-wide mode.
	pgOperatorClusterRoleName = "percona-pg-operator"

	// pgClusterWideNamespace is a namespace other than the operator's, where the cluster-wide
	// test installs percona-pg-db.
	pgClusterWideNamespace = "percona-pg-cluster-wide"
)

const (
	// pgOperatorCustomValuesSecret is the optional Secret the operator HelmRelease reads custom values from.
	pgOperatorCustomValuesSecret = pgOperatorAppName + "-custom-values"

	// pgOperatorClusterWideValues switches the operator to cluster-wide mode.
	pgOperatorClusterWideValues = "watchAllNamespaces: true\n"
)

// progressLog prints the progress of a wait, one line per change, with the time elapsed since
// the wait started. Polls that see no change print nothing, so the log shows only transitions.
type progressLog struct {
	subject string
	start   time.Time
	last    string
}

func newProgressLog(subject string) *progressLog {
	return &progressLog{subject: subject, start: time.Now()}
}

// report prints the status if it differs from the last one printed.
func (p *progressLog) report(format string, args ...interface{}) {
	status := fmt.Sprintf(format, args...)
	if status == p.last {
		return
	}
	p.last = status

	elapsed := time.Since(p.start).Round(time.Second)
	GinkgoWriter.Printf("  [%6s] %s: %s\n", elapsed, p.subject, status)
}

// waitForHelmReleaseInNamespace waits until a HelmRelease is Ready. If reason is not empty, the
// Ready condition must also have that reason. It logs only the Ready condition, when it changes.
func waitForHelmReleaseInNamespace(ctx context.Context, name, namespace, reason string) {
	hr := &fluxhelmv2.HelmRelease{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	progress := newProgressLog(fmt.Sprintf("HelmRelease %s/%s", namespace, name))

	Eventually(func() error {
		if err := k8sClient.Get(ctx, ctrlClient.ObjectKeyFromObject(hr), hr); err != nil {
			return err
		}

		ready := k8smeta.FindStatusCondition(hr.Status.Conditions, apimeta.ReadyCondition)
		if ready == nil {
			return fmt.Errorf("HelmRelease %s/%s has no Ready condition yet", namespace, name)
		}

		progress.report("Ready=%s (%s) %s", ready.Status, ready.Reason, ready.Message)
		if ready.Status != metav1.ConditionTrue || (reason != "" && ready.Reason != reason) {
			return fmt.Errorf("HelmRelease %s/%s: Ready=%s (%s), want Ready=True (%s)",
				namespace, name, ready.Status, ready.Reason, reason)
		}
		return nil
	}).WithPolling(catalog.PollInterval).WithTimeout(10 * time.Minute).Should(Succeed())
}

// cleanupPGClusterWide deletes the cluster-wide test namespace and then puts the operator back
// in namespace mode. Only needed on an existing cluster; kind clusters are deleted instead.
//
// The order matters: the database objects in the namespace carry operator finalizers. The
// operator must still watch that namespace, in cluster-wide mode, to remove them, or the
// namespace stays in Terminating.
func cleanupPGClusterWide(ctx context.Context) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: pgClusterWideNamespace}}
	if err := k8sClient.Delete(ctx, ns); err != nil && !apierrors.IsNotFound(err) {
		Expect(err).ToNot(HaveOccurred())
	}

	Eventually(func() bool {
		err := k8sClient.Get(ctx, ctrlClient.ObjectKeyFromObject(ns), ns)
		return apierrors.IsNotFound(err)
	}).WithPolling(catalog.PollInterval).WithTimeout(5*time.Minute).Should(BeTrue(),
		"namespace %s was not deleted", pgClusterWideNamespace)

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: pgOperatorCustomValuesSecret, Namespace: catalog.DefaultNamespace},
	}
	if err := k8sClient.Delete(ctx, secret); err != nil && !apierrors.IsNotFound(err) {
		Expect(err).ToNot(HaveOccurred())
	}
}

// latestAppHelmReleasePath returns the helmrelease directory of the latest version of an
// application, the same directory that catalog.App installs from.
func latestAppHelmReleasePath(app string) string {
	wd, err := os.Getwd()
	Expect(err).ToNot(HaveOccurred())

	base := wd
	if _, err := os.Stat(filepath.Join(wd, "applications")); os.IsNotExist(err) {
		base = filepath.Join(wd, "..", "..")
	}

	versions, err := filepath.Glob(filepath.Join(base, "applications", app, "*"))
	Expect(err).ToNot(HaveOccurred())
	Expect(versions).ToNot(BeEmpty(), "no versions found for %s", app)

	return filepath.Join(versions[len(versions)-1], "helmrelease")
}

// createNamespace creates a namespace if it doesn't exist yet.
func createNamespace(ctx context.Context, name string) {
	ns := &unstructured.Unstructured{}
	ns.SetAPIVersion("v1")
	ns.SetKind("Namespace")
	ns.SetName(name)

	err := k8sClient.Create(ctx, ns)
	if !apierrors.IsAlreadyExists(err) {
		Expect(err).ToNot(HaveOccurred())
	}
}

// waitForPGOperator waits until the PerconaPGCluster CRD exists and the operator Deployment is available.
func waitForPGOperator(ctx context.Context) {
	crdProgress := newProgressLog("CRD " + pgClusterCRDName)
	Eventually(func() error {
		crd := &unstructured.Unstructured{}
		crd.SetAPIVersion("apiextensions.k8s.io/v1")
		crd.SetKind("CustomResourceDefinition")
		if err := k8sClient.Get(ctx, ctrlClient.ObjectKey{Name: pgClusterCRDName}, crd); err != nil {
			crdProgress.report("not found yet")
			return err
		}
		crdProgress.report("installed")
		return nil
	}).WithPolling(catalog.PollInterval).WithTimeout(5 * time.Minute).Should(Succeed())

	deployProgress := newProgressLog(
		fmt.Sprintf("Deployment %s/%s", catalog.DefaultNamespace, pgOperatorDeploymentName),
	)
	Eventually(func() (int64, error) {
		deploy := &unstructured.Unstructured{}
		deploy.SetAPIVersion("apps/v1")
		deploy.SetKind("Deployment")
		key := ctrlClient.ObjectKey{Namespace: catalog.DefaultNamespace, Name: pgOperatorDeploymentName}
		if err := k8sClient.Get(ctx, key, deploy); err != nil {
			deployProgress.report("not found yet")
			return 0, err
		}

		available, _, err := unstructured.NestedInt64(deploy.Object, "status", "availableReplicas")
		deployProgress.report("%d replica(s) available", available)
		return available, err
	}).WithPolling(catalog.PollInterval).WithTimeout(5 * time.Minute).Should(BeNumerically(">=", 1))
}

var _ = Describe("percona-pg-operator Tests", Label(pgOperatorAppName), func() {
	Describe("Installing percona-pg-operator", Ordered, Label("install"), func() {
		var a *catalog.App

		BeforeAll(func() {
			By("Creating the kind cluster")
			err := SetupKindCluster()
			Expect(err).ToNot(HaveOccurred())

			By("Installing Flux")
			err = env.InstallLatestFlux(ctx)
			Expect(err).ToNot(HaveOccurred())
		})

		AfterAll(func() {
			if useExistingCluster {
				cleanupPGClusterWide(ctx)
				return
			}

			if os.Getenv("SKIP_CLUSTER_TEARDOWN") != "" {
				return
			}

			err := env.Destroy(ctx)
			Expect(err).ToNot(HaveOccurred())
		})

		It("should install successfully", func() {
			a = catalog.NewAppScenario(pgOperatorAppName, *appVersion).(*catalog.App)

			By(fmt.Sprintf("Installing %s @ %s", a.Name(), *appVersion))
			err := a.Install(ctx, env)
			Expect(err).ToNot(HaveOccurred())

			waitForHelmReleaseInNamespace(ctx, a.Name(), catalog.DefaultNamespace, "")
		})

		It("should install the CRDs and run the operator", func() {
			waitForPGOperator(ctx)
		})

		// The cluster-wide specs reuse this cluster: they switch the installed operator to
		// cluster-wide mode instead of provisioning a new cluster.
		It("should switch to cluster-wide mode", Label("cluster-wide"), func() {
			By("Setting watchAllNamespaces: true in the operator custom values")
			createCustomValuesSecret(
				ctx, pgOperatorCustomValuesSecret, catalog.DefaultNamespace, pgOperatorClusterWideValues,
			)

			By("Waiting for Flux to upgrade the operator")
			waitForHelmReleaseInNamespace(ctx, a.Name(), catalog.DefaultNamespace, fluxhelmv2.UpgradeSucceededReason)
			waitForPGOperator(ctx)

			By("Checking that the operator uses a ClusterRole")
			Eventually(func() error {
				cr := &unstructured.Unstructured{}
				cr.SetAPIVersion("rbac.authorization.k8s.io/v1")
				cr.SetKind("ClusterRole")
				if err := k8sClient.Get(ctx, ctrlClient.ObjectKey{Name: pgOperatorClusterRoleName}, cr); err != nil {
					return fmt.Errorf("ClusterRole %s: %w", pgOperatorClusterRoleName, err)
				}
				return nil
			}).WithPolling(catalog.PollInterval).WithTimeout(2 * time.Minute).Should(Succeed())
		})

		It("should manage a percona-pg-db cluster in another namespace", Label("cluster-wide"), func() {
			By(fmt.Sprintf("Creating namespace %s and the percona-pg-db test values", pgClusterWideNamespace))
			createNamespace(ctx, pgClusterWideNamespace)
			createPGDBTestValues(ctx, pgClusterWideNamespace)

			path := latestAppHelmReleasePath(pgDBAppName)
			By(fmt.Sprintf("Installing %s from %s in namespace %s", pgDBAppName, path, pgClusterWideNamespace))

			err := env.ApplyKustomizations(ctx, path, map[string]string{
				"releaseNamespace": pgClusterWideNamespace,
				"releaseName":      pgDBAppName,
			})
			Expect(err).ToNot(HaveOccurred())

			waitForHelmReleaseInNamespace(ctx, pgDBAppName, pgClusterWideNamespace, "")
			waitForPGClusterReady(ctx, pgClusterWideNamespace)
		})
	})
})
