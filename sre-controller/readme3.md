# Kubernetes SRE Auto-Healing Controller (Otomatik İyileştirme Denetleyicisi)

Bu proje, Go (Golang) diliyle yazılmış özel bir Kubernetes controller (denetleyici) uygulamasıdır. Cluster'ı sürekli olarak izler, pod loglarındaki ve event'lerindeki spesifik uygulama hatalarını yakalar ve arızalı pod'ları otomatik olarak yeniden başlatır (auto-remediation/auto-healing). Ayrıca, node kaynak limitlerini denetleyerek limitler zorlandığında bir mesaj kuyruğuna (Redis) uyarı event'leri fırlatır.

## Mimari ve Tasarım Kararları

* **Altyapı (Infrastructure):** Yerel ortamda kolayca ayağa kaldırılabilen, hafif ve taşınabilir bir Kubernetes ortamı sağlamak amacıyla `kind` (Kubernetes in Docker) tercih edilmiştir.
* **Gözlemlenebilirlik (Monitoring & Logging):** Sistem metriklerini toplamak için endüstri standardı olan `kube-prometheus-stack` kurulmuştur. Pod'ların ürettiği JSON formatındaki logları merkezi bir yerde toplamak ve anlamlandırmak için ELK Stack (Elasticsearch, Kibana, Fluent-bit) mimarisi kurgulanmıştır.
* **Mesaj Kuyruğu (Message Queue):** Node limit uyarısı event'lerini hızlı ve hafif bir şekilde kuyruğa eklemek amacıyla standalone (tekil) bir **Redis** instance'ı konumlandırılmıştır.
* **Controller Mantığı (Go):** Projede OperatorSDK gibi ağır framework'ler yerine, Kubernetes API'si ile en yalın ve doğrudan etkileşimi kurmak, aynı zamanda Go standart paket yapısı ve core pratiklerine bağlı kalmak adına resmi `client-go` kütüphanesi kullanılmıştır.
* **Eşzamanlılık ve Dağıtık Sistem Yönetimi (Concurrency):** Uygulama cluster içinde birden fazla instance (kopyalama gereksinimleri - replicas: 2) olarak çalışacak şekilde tasarlanmıştır. Aynı anda çalışan iki controller'ın aynı pod'a mükerrer müdahale etmesini (race condition) engellemek amacıyla, Kubernetes API'sinin yerleşik **Leader Election** (`resourcelock/leases`) mekanizması Go kodu içinde aktif edilmiştir.

## Sistem Mimarisi ve Akış Diyagramı

\`\`\`mermaid
graph TD
    subgraph K8s Cluster
        Controller[SRE Go Controller]
        API[K8s API Server]
        Prometheus[Prometheus]
        Redis[Redis Queue]
        App[Dummy App Pod]
        Fluent[Fluent-bit / ELK]
    end

    Controller -->|1. Dinler / İzler| API
    Controller -->|2. Metrikleri Sorgular| Prometheus
    Controller -->|3. Node Baskısı Oluşursa Event Fırlatır| Redis
    App -.->|4. JSON Hata Logu Üretir| Fluent
    Fluent -.->|5. Logları Taşır / Saklar| API
    Controller -->|6. Hata Durumunda Pod'u Siler/Restart Eder| API
\`\`\`

## Gereksinimler
* Docker Desktop veya OrbStack
* `kind`, `kubectl`, `helm`, `go` CLI araçları

## Hızlı Başlangıç ve Kurulum (Deployment)

1. **Altyapının ve Cluster'ın Hazırlanması:**
   Aşağıdaki standart komutlarla cluster oluşturulur ve resmi Helm Chart'ları kullanılarak Prometheus, ELK ve Redis servisleri kurulur:
   \`\`\`bash
   kind create cluster --name sre-case
   helm repo add bitnami https://charts.bitnami.com/bitnami
   helm install redis bitnami/redis --namespace queue --create-namespace --set architecture=standalone
   \`\`\`
   *(Not: Prometheus ve ELK kurulumları da ilgili resmi Helm repoları eklenerek cluster'a default ayarlarla dahil edilmiştir).*

2. **Test (Dummy) Uygulamasının Dağıtılması:**
   Sistemin hata yakalama kabiliyetini test etmek amacıyla her 15 saniyede bir `CRITICAL_APP_FAILURE` şeklinde JSON hata logu basan sahte backend uygulaması ayağa kaldırılır:
   \`\`\`bash
   kubectl apply -f dummy-app.yaml
   \`\`\`

3. **SRE Controller'ın Yayına Alınması:**
   Yazdığımız Go uygulaması, multi-stage Dockerfile ile optimize edilerek derlenir, imaj cluster'a yüklenir ve en az yetki prensibine (Least Privilege RBAC) uygun kısıtlı rol tanımlarıyla (ServiceAccount, ClusterRole) deploy edilir:
   \`\`\`bash
   kubectl apply -f controller-deployment.yaml
   \`\`\`

4. **Otomatik İyileştirme (Auto-Healing) Sürecinin İzlenmesi:**
   Yazdığımız denetleyicinin hatayı canlı olarak nasıl yakalayıp pod'u saniyeler içinde restart ettiğini şu komutla izleyebilirsiniz:
   \`\`\`bash
   kubectl logs -l app=sre-controller -f
   \`\`\`

   