package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/w7panel/sysrunc/admission/admission"
	"github.com/w7panel/sysrunc/admission/podcgroup"
	containerdUtils "github.com/w7panel/sysrunc/libs/containerdUtils"
	admissionregistrationv1client "k8s.io/client-go/kubernetes/typed/admissionregistration/v1"
	coordinationv1client "k8s.io/client-go/kubernetes/typed/coordination/v1"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/leaderelection"
)

var (
	version  = "unknown"
	revision = "unknown"
)

const defaultCertificateRotationInterval = 6 * time.Hour
const defaultCertificateRenewalWindow = 90 * 24 * time.Hour
const defaultCertificateSecretRefreshInterval = time.Minute

var (
	errIncompleteTLSFiles   = errors.New("tls-cert and tls-key must be configured together")
	errInsecureHTTPDisabled = errors.New("plaintext HTTP requires --allow-insecure-http")
)

const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 15 * time.Second
	writeTimeout      = 15 * time.Second
	idleTimeout       = 60 * time.Second
)

type bootstrapTLSRuntime struct {
	clients  admission.LifecycleClients
	manager  *admission.LifecycleManager
	reloader *admission.CertificateReloader
}

type serveConfig struct {
	bootstrapWebhook  bool
	tlsCert           string
	tlsKey            string
	allowInsecureHTTP bool
}

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	addr := flag.String("addr", ":9443", "https listen address")
	tlsCert := flag.String("tls-cert", "", "tls certificate path")
	tlsKey := flag.String("tls-key", "", "tls key path")
	bootstrapWebhook := flag.Bool("bootstrap-webhook", false, "bootstrap webhook certificates and Kubernetes webhook configuration")
	allowInsecureHTTP := flag.Bool("allow-insecure-http", false, "allow plaintext HTTP without TLS; development only")
	podCgroupController := flag.Bool("pod-cgroup-controller", false, "manage pod cgroup CPU and memory limits for sysrunc FS pods")
	podCgroupRoot := flag.String("pod-cgroup-root", "/sys/fs/cgroup", "host cgroup filesystem root")
	podCgroupNode := flag.String("pod-cgroup-node", os.Getenv("NODE_NAME"), "node name for pod cgroup management")
	containerdConfigDir := flag.String("containerd-config-dir", "", "containerd config directory used to detect sandbox image")
	defaultRuncAdapter := flag.Bool("default-runc-adapter", false, "allow Sysrunc annotations on Pods without a RuntimeClass")
	defaultRuncRootfs := flag.Bool("default-runc-rootfs", false, "allow rootfs rw-layer on the default runc snapshotter")
	additionalRuntimeClasses := flag.String("additional-runtime-classes", "", "comma-separated OCI adapter RuntimeClass names allowed to use Sysrunc annotations")
	additionalSeccompRuntimeClasses := flag.String("additional-seccomp-runtime-classes", "", "comma-separated additional RuntimeClass names verified to enforce seccomp on init and exec")
	namespace := flag.String("namespace", defaultNamespace(), "namespace for webhook-owned runtime resources")
	serviceName := flag.String("service-name", "sysrunc-admission", "Kubernetes Service name for webhook callbacks")
	servicePort := flag.Int("service-port", 443, "Kubernetes Service port for webhook callbacks")
	webhookName := flag.String("webhook-name", admission.WebhookName, "MutatingWebhookConfiguration name")
	caSecretName := flag.String("ca-secret-name", "sysrunc-admission-webhook-ca", "CA Secret name")
	tlsSecretName := flag.String("tls-secret-name", "sysrunc-admission-webhook-tls", "TLS Secret name")
	leaseName := flag.String("lease-name", "sysrunc-admission-webhook-init", "initialization Lease name")
	leaderIdentityOverride := flag.String("leader-identity", "", "leader election identity override; defaults to hostname")
	rotationInterval := flag.Duration("certificate-rotation-interval", defaultCertificateRotationInterval, "certificate rotation check interval")
	renewalWindow := flag.Duration("certificate-renewal-window", defaultCertificateRenewalWindow, "certificate renewal window before expiration")
	secretRefreshInterval := flag.Duration("certificate-secret-refresh-interval", defaultCertificateSecretRefreshInterval, "serving TLS Secret refresh interval for all replicas")
	flag.Parse()
	if *showVersion {
		fmt.Printf("sysrunc-admission %s %s\n", version, revision)
		return
	}
	if *podCgroupController {
		if *podCgroupNode == "" {
			log.Fatal("pod-cgroup-node or NODE_NAME is required")
		}
		config, err := rest.InClusterConfig()
		if err != nil {
			log.Fatal(err)
		}
		client, err := corev1client.NewForConfig(config)
		if err != nil {
			log.Fatal(err)
		}
		if err := podcgroup.Run(context.Background(), client, *podCgroupNode, *podCgroupRoot); err != nil {
			log.Fatal(err)
		}
		return
	}

	sandboxImage, err := sandboxImageFromConfig(*containerdConfigDir)
	if err != nil {
		log.Fatal(err)
	}
	mutatorConfig := admission.Config{SandboxImage: sandboxImage, DefaultRuncAdapter: *defaultRuncAdapter, DefaultRuncRootfs: *defaultRuncRootfs, AdditionalRuntimeClasses: strings.Split(*additionalRuntimeClasses, ","), AdditionalSeccompRuntimeClasses: strings.Split(*additionalSeccompRuntimeClasses, ",")}
	if inCluster, err := rest.InClusterConfig(); err == nil {
		coreClient, err := corev1client.NewForConfig(inCluster)
		if err != nil {
			log.Fatal(err)
		}
		mutatorConfig.PVCs = coreClient
	}
	mutator := admission.NewMutator(mutatorConfig)
	server := admission.NewServer(mutator)
	if err := validateServeConfig(serveConfig{
		bootstrapWebhook:  *bootstrapWebhook,
		tlsCert:           *tlsCert,
		tlsKey:            *tlsKey,
		allowInsecureHTTP: *allowInsecureHTTP,
	}); err != nil {
		log.Fatal(err)
	}
	log.Printf("starting sysrunc admission on %s sandboxImage=%s", *addr, sandboxImage)
	if *bootstrapWebhook {
		ctx := context.Background()
		lifecycleConfig := admission.LifecycleConfig{
			Namespace:     *namespace,
			ServiceName:   *serviceName,
			ServicePort:   int32(*servicePort),
			CASecretName:  *caSecretName,
			TLSSecretName: *tlsSecretName,
			LeaseName:     *leaseName,
			WebhookName:   *webhookName,
			RenewalWindow: *renewalWindow,
		}
		bootstrapRuntime, err := bootstrapTLS(lifecycleConfig)
		if err != nil {
			log.Fatal(err)
		}
		identity, err := leaderIdentity(*leaderIdentityOverride)
		if err != nil {
			log.Fatal(err)
		}
		startCertificateRotationLeaderElection(ctx, certificateRotationLeaderRuntime{
			leases:   bootstrapRuntime.clients.LeaseClient,
			config:   lifecycleConfig,
			identity: identity,
			interval: *rotationInterval,
			manager:  bootstrapRuntime.manager,
			reloader: bootstrapRuntime.reloader,
		})
		refreshConfig := admission.TLSCertificateRefreshConfig{
			Secrets:  bootstrapRuntime.clients.Secrets,
			Secret:   lifecycleConfig.TLSSecretName,
			Interval: *secretRefreshInterval,
			Reloader: bootstrapRuntime.reloader,
			ErrorHandler: func(err error) {
				log.Printf("refresh tls certificate from secret failed: %v", err)
			},
		}
		if err := admission.WaitForTLSCertificateFromSecret(ctx, refreshConfig); err != nil {
			log.Fatal(err)
		}
		go func() {
			if err := admission.RunTLSCertificateRefreshLoop(ctx, refreshConfig); err != nil {
				log.Printf("certificate secret refresh loop failed: %v", err)
			}
		}()
		httpServer := newAdmissionHTTPServer(*addr, server, dynamicTLSConfig(bootstrapRuntime.reloader))
		log.Fatal(httpServer.ListenAndServeTLS("", ""))
	}
	if *tlsCert != "" && *tlsKey != "" {
		httpServer := newAdmissionHTTPServer(*addr, server, &tls.Config{MinVersion: tls.VersionTLS12})
		log.Fatal(httpServer.ListenAndServeTLS(*tlsCert, *tlsKey))
	}
	httpServer := newAdmissionHTTPServer(*addr, server, nil)
	log.Fatal(httpServer.ListenAndServe())
}

func defaultNamespace() string {
	if namespace := os.Getenv("POD_NAMESPACE"); namespace != "" {
		return namespace
	}
	return "sysrunc-system"
}

func sandboxImageFromConfig(containerdConfigDir string) (string, error) {
	if containerdConfigDir == "" {
		return containerdUtils.GetSandboxImage()
	}
	return containerdUtils.GetSandboxImageFromDir(containerdConfigDir)
}

func leaderIdentity(override string) (string, error) {
	if override != "" {
		return override, nil
	}
	return os.Hostname()
}

func dynamicTLSConfig(reloader *admission.CertificateReloader) *tls.Config {
	return &tls.Config{GetCertificate: reloader.GetCertificate, MinVersion: tls.VersionTLS12}
}

func newAdmissionHTTPServer(addr string, handler http.Handler, tlsConfig *tls.Config) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		TLSConfig:         tlsConfig,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
}

func validateServeConfig(config serveConfig) error {
	if (config.tlsCert == "") != (config.tlsKey == "") {
		return errIncompleteTLSFiles
	}
	if config.bootstrapWebhook || config.tlsCert != "" || config.allowInsecureHTTP {
		return nil
	}
	return errInsecureHTTPDisabled
}

func bootstrapTLS(config admission.LifecycleConfig) (bootstrapTLSRuntime, error) {
	clients, err := inClusterLifecycleClients(config.Namespace)
	if err != nil {
		return bootstrapTLSRuntime{}, err
	}
	return bootstrapTLSWithClients(clients, config), nil
}

func bootstrapTLSWithClients(clients admission.LifecycleClients, config admission.LifecycleConfig) bootstrapTLSRuntime {
	manager := admission.NewLifecycleManager(clients, config)
	return bootstrapTLSRuntime{
		clients:  clients,
		manager:  manager,
		reloader: admission.NewEmptyCertificateReloader(),
	}
}

func inClusterLifecycleClients(namespace string) (admission.LifecycleClients, error) {
	restConfig, err := rest.InClusterConfig()
	if err != nil {
		return admission.LifecycleClients{}, err
	}
	coreClient, err := corev1client.NewForConfig(restConfig)
	if err != nil {
		return admission.LifecycleClients{}, err
	}
	coordinationClient, err := coordinationv1client.NewForConfig(restConfig)
	if err != nil {
		return admission.LifecycleClients{}, err
	}
	admissionregistrationClient, err := admissionregistrationv1client.NewForConfig(restConfig)
	if err != nil {
		return admission.LifecycleClients{}, err
	}
	return admission.LifecycleClients{
		Secrets:                       coreClient.Secrets(namespace),
		Leases:                        coordinationClient.Leases(namespace),
		LeaseClient:                   coordinationClient,
		MutatingWebhookConfigurations: admissionregistrationClient.MutatingWebhookConfigurations(),
	}, nil
}

type certificateRotationLeaderRuntime struct {
	leases   coordinationv1client.LeasesGetter
	config   admission.LifecycleConfig
	identity string
	interval time.Duration
	manager  *admission.LifecycleManager
	reloader *admission.CertificateReloader
}

func startCertificateRotationLeaderElection(ctx context.Context, runtime certificateRotationLeaderRuntime) {
	lock := admission.NewLeaseLock(runtime.leases, runtime.config, runtime.identity)
	go func() {
		err := admission.RunLeaderElection(ctx, lock, admission.DefaultLeaderElectionConfig(), leaderelection.LeaderCallbacks{
			OnStartedLeading: func(ctx context.Context) {
				loop := admission.NewCertificateRotationLoop(runtime.manager, runtime.reloader, runtime.interval)
				loop.SetErrorHandler(func(err error) {
					log.Printf("certificate rotation reconcile failed: %v", err)
				})
				if err := loop.Run(ctx); err != nil {
					log.Printf("certificate rotation loop failed: %v", err)
				}
			},
		})
		if err != nil {
			log.Printf("certificate rotation leader election failed: %v", err)
		}
	}()
}
