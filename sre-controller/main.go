package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
)

var (
	redisClient *redis.Client
	ctx         = context.Background()
)

func main() {
	log.Println("SRE Controller başlatılıyor...")

	// 1. K8s Client Bağlantısı (Hem cluster içi hem de local Mac ortamı için)
	config, err := rest.InClusterConfig()
	if err != nil {
		homeDir, _ := os.UserHomeDir()
		kubeconfig := filepath.Join(homeDir, ".kube", "config")
		config, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
		if err != nil {
			log.Fatalf("Kubeconfig okunamadı: %v", err)
		}
	}

	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		log.Fatalf("K8s Client oluşturulamadı: %v", err)
	}

	// 2. Redis Bağlantısı (Node limit event'lerini atmak için)
	redisClient = redis.NewClient(&redis.Options{
		Addr: "redis-master.queue.svc.cluster.local:6379", // Cluster içi adres
	})

	// 3. Concurrency ve Çoklu Instance Yönetimi (Leader Election)
	// Uygulama birden fazla kopyada çalışsa bile (Concurrency requirements), sadece "Leader" olan işlem yapar.
	lockName := "sre-controller-lock"
	lockNamespace := "default"
	id := "sre-controller-instance-" + os.Getenv("HOSTNAME")

	lock := &resourcelock.LeaseLock{
		LeaseMeta: metav1.ObjectMeta{
			Name:      lockName,
			Namespace: lockNamespace,
		},
		Client: clientset.CoordinationV1(),
		LockConfig: resourcelock.ResourceLockConfig{
			Identity: id,
		},
	}

	leaderelection.RunOrDie(ctx, leaderelection.LeaderElectionConfig{
		Lock:            lock,
		ReleaseOnCancel: true,
		LeaseDuration:   15 * time.Second,
		RenewDeadline:   10 * time.Second,
		RetryPeriod:     2 * time.Second,
		Callbacks: leaderelection.LeaderCallbacks{
			OnStartedLeading: func(ctx context.Context) {
				log.Printf("%s leader seçildi. İzleme başlıyor...", id)
				runControllerLogic(clientset) // Asıl mantık burada başlıyor
			},
			OnStoppedLeading: func() {
				log.Printf("%s leaderliği kaybetti.", id)
			},
			OnNewLeader: func(identity string) {
				if identity != id {
					log.Printf("Yeni leader seçildi: %s", identity)
				}
			},
		},
	})
}

// runControllerLogic periyodik olarak K8s ortamını ve metrikleri denetler
func runControllerLogic(clientset *kubernetes.Clientset) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			checkNodeLimits(clientset)
			checkPodErrorsAndRestart(clientset)
		}
	}
}

// Node limitlerini kontrol eder. Baskı varsa Redis kuyruğuna event fırlatır.
func checkNodeLimits(clientset *kubernetes.Clientset) {
	nodes, err := clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		log.Printf("Node'lar listelenirken hata: %v", err)
		return
	}

	for _, node := range nodes.Items {
		for _, condition := range node.Status.Conditions {
			// Limitler zorlandığında (Memory veya Disk baskısı) event yarat
			if (condition.Type == v1.NodeMemoryPressure || condition.Type == v1.NodeDiskPressure) && condition.Status == v1.ConditionTrue {
				eventMsg := fmt.Sprintf(`{"event": "NODE_LIMIT_WARNING", "node": "%s", "reason": "%s"}`, node.Name, condition.Type)

				// Sadece loglamakla kalmaz, Redis kuyruğuna mesaj olarak ekler
				err := redisClient.LPush(ctx, "node_limit_events", eventMsg).Err()
				if err != nil {
					log.Printf("Kuyruğa event yazılamadı (Redis'e dışarıdan ulaşılamıyor olabilir): %v", err)
				} else {
					log.Printf("Node sınır uyarısı kuyruğa eklendi: %s", eventMsg)
				}
			}
		}
	}
}

// Loglarında veya eventlerinde spesifik hata olan Pod'ları bulur ve yeniden başlatır (siler)
func checkPodErrorsAndRestart(clientset *kubernetes.Clientset) {
	// Sadece dummy-app etiketli podları bul
	pods, err := clientset.CoreV1().Pods("default").List(ctx, metav1.ListOptions{
		LabelSelector: "app=dummy-app",
	})
	if err != nil {
		log.Printf("Pod'lar listelenirken hata: %v", err)
		return
	}

	for _, pod := range pods.Items {
		// Logları çek
		req := clientset.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &v1.PodLogOptions{TailLines: int64Ptr(10)})
		podLogs, err := req.DoRaw(ctx)
		if err != nil {
			continue
		}

		// Belirli hatayı tespit et ("CRITICAL_APP_FAILURE")
		if strings.Contains(string(podLogs), "CRITICAL_APP_FAILURE") {
			log.Printf("Hata tespit edildi! Pod yeniden başlatılıyor (Siliniyor): %s", pod.Name)

			// Pod'u sil (Deployment kuralı gereği otomatik olarak yedeği kalkacaktır - bu K8s'deki standart restart mantığıdır)
			err = clientset.CoreV1().Pods(pod.Namespace).Delete(ctx, pod.Name, metav1.DeleteOptions{})
			if err != nil {
				log.Printf("Pod silinirken hata: %v", err)
			} else {
				log.Printf("Pod başarıyla restart edildi: %s", pod.Name)
			}
		}
	}
}

func int64Ptr(i int64) *int64 { return &i }
