package suites

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrlClient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/nutanix-cloud-native/nkp-partner-catalog/apptests/catalog"
)

const (
	pgDBAppName = "percona-pg-db"

	// pgClusterName is the PerconaPGCluster that the pg-db chart creates. The application
	// sets fullnameOverride to the release name, which is the application name.
	pgClusterName = "percona-pg-db"

	// pgDBCustomValuesSecret is the optional Secret the HelmRelease reads custom values from.
	pgDBCustomValuesSecret = pgDBAppName + "-custom-values"

	// pgDBTestValues adapts the cluster to the test environment:
	//   - The test environment installs only the cert-manager CRDs, not cert-manager itself.
	//     With the default certManagementPolicy "auto", the operator sees the CRDs, tries to
	//     use cert-manager and never creates the cluster. "operatorProvidedOnly" makes the
	//     operator generate the certificates itself.
	//   - One PostgreSQL instance and one PgBouncer pod keep the test fast on kind.
	// Helm replaces lists, so the instance keeps the chart's dataVolumeClaimSpec fields.
	pgDBTestValues = `tls:
  certManagementPolicy: operatorProvidedOnly
instances:
  - name: instance1
    replicas: 1
    dataVolumeClaimSpec:
      accessModes:
        - ReadWriteOnce
      resources:
        requests:
          storage: 1Gi
proxy:
  pgBouncer:
    replicas: 1
`
)

// createPGDBTestValues creates the percona-pg-db custom values Secret with pgDBTestValues.
func createPGDBTestValues(ctx context.Context, namespace string) {
	createCustomValuesSecret(ctx, pgDBCustomValuesSecret, namespace, pgDBTestValues)
}

// createCustomValuesSecret creates a custom values Secret for a HelmRelease, or replaces it
// if it already exists (for example on an existing cluster).
func createCustomValuesSecret(ctx context.Context, name, namespace, values string) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		StringData: map[string]string{"values.yaml": values},
	}

	err := k8sClient.Create(ctx, secret)
	if apierrors.IsAlreadyExists(err) {
		Expect(k8sClient.Delete(ctx, secret)).To(Succeed())
		err = k8sClient.Create(ctx, secret)
	}
	Expect(err).ToNot(HaveOccurred())
}

// installPGOperator installs the latest percona-pg-operator, which percona-pg-db depends on,
// and waits until the operator runs.
func installPGOperator(ctx context.Context) {
	op := catalog.NewAppScenario(pgOperatorAppName, "").(*catalog.App)
	By(fmt.Sprintf("Installing dependency %s (latest)", op.Name()))

	err := op.Install(ctx, env)
	Expect(err).ToNot(HaveOccurred())

	waitForHelmReleaseInNamespace(ctx, op.Name(), catalog.DefaultNamespace, "")
	waitForPGOperator(ctx)
}

// waitForPGClusterReady waits until the operator reports the PostgreSQL cluster in the
// namespace as ready. It logs the cluster state and how many PostgreSQL and PgBouncer pods
// are ready, when they change.
func waitForPGClusterReady(ctx context.Context, namespace string) {
	pg := &unstructured.Unstructured{}
	pg.SetAPIVersion("pgv2.percona.com/v2")
	pg.SetKind("PerconaPGCluster")
	progress := newProgressLog(fmt.Sprintf("PerconaPGCluster %s/%s", namespace, pgClusterName))

	Eventually(func() error {
		key := ctrlClient.ObjectKey{Namespace: namespace, Name: pgClusterName}
		if err := k8sClient.Get(ctx, key, pg); err != nil {
			progress.report("not found yet")
			return err
		}

		state, _, err := unstructured.NestedString(pg.Object, "status", "state")
		if err != nil {
			return err
		}
		pgReady, _, _ := unstructured.NestedInt64(pg.Object, "status", "postgres", "ready")
		pgSize, _, _ := unstructured.NestedInt64(pg.Object, "status", "postgres", "size")
		bouncerReady, _, _ := unstructured.NestedInt64(pg.Object, "status", "pgbouncer", "ready")
		bouncerSize, _, _ := unstructured.NestedInt64(pg.Object, "status", "pgbouncer", "size")

		progress.report("state=%q, postgres %d/%d ready, pgbouncer %d/%d ready",
			state, pgReady, pgSize, bouncerReady, bouncerSize)
		if state != "ready" {
			return fmt.Errorf("PerconaPGCluster %s not ready yet (state %q)", pgClusterName, state)
		}

		return nil
	}).WithPolling(5 * time.Second).WithTimeout(20 * time.Minute).Should(Succeed())
}

// waitForPGBackupReady waits until every pgBackRest repository of the PostgreSQL cluster in
// the namespace has its stanza created and its first full backup completed. The operator
// takes that backup right after it creates the stanza, and reports it as
// replicaCreateBackupComplete.
func waitForPGBackupReady(ctx context.Context, namespace string) {
	pg := &unstructured.Unstructured{}
	pg.SetAPIVersion("pgv2.percona.com/v2")
	pg.SetKind("PerconaPGCluster")
	progress := newProgressLog(fmt.Sprintf("pgBackRest %s/%s", namespace, pgClusterName))

	Eventually(func() error {
		key := ctrlClient.ObjectKey{Namespace: namespace, Name: pgClusterName}
		if err := k8sClient.Get(ctx, key, pg); err != nil {
			return err
		}

		repos, _, err := unstructured.NestedSlice(pg.Object, "status", "pgbackrest", "repos")
		if err != nil {
			return err
		}
		if len(repos) == 0 {
			progress.report("no repositories reported yet")
			return fmt.Errorf("PerconaPGCluster %s reports no pgBackRest repositories yet", pgClusterName)
		}

		var summary []string
		var pending error
		for _, r := range repos {
			repo, ok := r.(map[string]interface{})
			if !ok {
				return fmt.Errorf("unexpected pgBackRest repository status: %v", r)
			}

			name, _, _ := unstructured.NestedString(repo, "name")
			stanza, _, _ := unstructured.NestedBool(repo, "stanzaCreated")
			backup, _, _ := unstructured.NestedBool(repo, "replicaCreateBackupComplete")
			summary = append(summary, fmt.Sprintf("%s stanza=%t full-backup=%t", name, stanza, backup))

			switch {
			case pending != nil:
			case !stanza:
				pending = fmt.Errorf("pgBackRest %s: stanza not created yet", name)
			case !backup:
				pending = fmt.Errorf("pgBackRest %s: first full backup not complete yet", name)
			}
		}

		progress.report("%s", strings.Join(summary, ", "))
		return pending
	}).WithPolling(5 * time.Second).WithTimeout(10 * time.Minute).Should(Succeed())
}

var _ = Describe("percona-pg-db Tests", Label(pgDBAppName), func() {
	Describe("Installing percona-pg-db", Ordered, Label("install"), func() {
		var a *catalog.App

		BeforeAll(func() {
			By("Creating the kind cluster")
			err := SetupKindCluster()
			Expect(err).ToNot(HaveOccurred())

			By("Installing Flux")
			err = env.InstallLatestFlux(ctx)
			Expect(err).ToNot(HaveOccurred())

			installPGOperator(ctx)

			By("Creating the percona-pg-db test values")
			createPGDBTestValues(ctx, catalog.DefaultNamespace)
		})

		AfterAll(func() {
			if useExistingCluster || os.Getenv("SKIP_CLUSTER_TEARDOWN") != "" {
				return
			}

			err := env.Destroy(ctx)
			Expect(err).ToNot(HaveOccurred())
		})

		It("should install successfully", func() {
			a = catalog.NewAppScenario(pgDBAppName, *appVersion).(*catalog.App)

			By(fmt.Sprintf("Installing %s @ %s", a.Name(), *appVersion))
			err := a.Install(ctx, env)
			Expect(err).ToNot(HaveOccurred())

			waitForHelmReleaseInNamespace(ctx, a.Name(), catalog.DefaultNamespace, "")
		})

		It("should bring the PostgreSQL cluster to ready", func() {
			waitForPGClusterReady(ctx, catalog.DefaultNamespace)
		})

		It("should create the pgBackRest stanza and complete the first full backup", func() {
			waitForPGBackupReady(ctx, catalog.DefaultNamespace)
		})
	})
})
