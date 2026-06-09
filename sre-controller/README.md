# Kubernetes SRE Auto-Healing Controller (Otomatik İyileştirme Denetleyicisi)

Bu proje, Go (Golang) diliyle yazılmış özel bir Kubernetes controller (denetleyici) uygulamasıdır. Cluster'ı sürekli olarak izler, pod loglarındaki ve event'lerindeki spesifik uygulama hatalarını yakalar ve arızalı pod'ları otomatik olarak yeniden başlatır (auto-remediation/auto-healing). Ayrıca, node kaynak limitlerini denetleyerek limitler zorlandığında bir mesaj kuyruğuna (Redis) uyarı event'leri fırlatır.

## Mimari ve Tasarım Kararları

* **Altyapı (Infrastructure):** Yerel ortamda kolayca ayağa kaldırılabilen, hafif ve taşınabilir bir Kubernetes ortamı sağlamak amacıyla `kind` tercih edilmiştir.
* **Gözlemlenebilirlik (Monitoring & Logging):** Sistem metriklerini toplamak için endüstri standardı olan `kube-prometheus-stack` kurulmuştur. Pod'ların ürettiği JSON formatındaki logları merkezi bir yerde toplamak ve anlamlandırmak için ELK Stack (Elasticsearch, Kibana, Fluent-bit) mimarisi kurgulanmıştır.
* **Mesaj Kuyruğu (Message Queue):** Node limit uyarısı event'lerini hızlı ve hafif bir şekilde kuyruğa eklemek amacıyla standalone (tekil) bir **Redis** instance'ı konumlandırılmıştır.
* **Controller Mantığı (Go):** Projede OperatorSDK gibi ağır framework'ler yerine, Kubernetes API'si ile en yalın ve doğrudan etkileşimi kurmak, aynı zamanda Go standart paket yapısı ve core pratiklerine bağlı kalmak adına resmi `client-go` kütüphanesi kullanılmıştır.
* **Eşzamanlılık ve Dağıtık Sistem Yönetimi (Concurrency):** Uygulama cluster içinde birden fazla instance olarak çalışacak şekilde tasarlanmıştır. Aynı anda çalışan iki controller'ın aynı pod'a mükerrer müdahale etmesini (race condition) engellemek amacıyla, Kubernetes API'sinin yerleşik **Leader Election** (`resourcelock/leases`) mekanizması Go kodu içinde aktif edilmiştir.

## Sistem Mimarisi ve Akış Diyagramı

```mermaid
graph TD
    subgraph K8s_Cluster [Kubernetes Cluster]
        K8s_API[K8s API Server]
        Controller[SRE Go Controller]
        
        subgraph Applications
            Dummy_App[Dummy App]
            Pod_X[Diger Podlar]
        end
        
        subgraph Gozlemlenebilirlik
            Fluentbit[Fluent-bit]
            ELK[ELK Stack]
            Prometheus[Prometheus]
        end
        
        subgraph Altyapi
            Redis_Queue[Redis Message Queue]
            Node[Kubernetes Node]
        end
    end

    Fluentbit -.->|Loglari Toplar| Dummy_App
    Fluentbit -.->|Loglari Toplar| Pod_X
    Fluentbit -.->|Loglari Gonderir| ELK
    
    Prometheus -.->|Metrikleri Toplar| K8s_API
    
    Controller -->|1. Metrik Sorgulama| Prometheus
    Controller -->|2. K8s Saglik Kontrolu| K8s_API
    Controller -->|3. Pod Restart Islemi| K8s_API
    Controller -->|4. Node Limit Kontrolu| Node
    Controller -->|5. Limit Uyarisi| Redis_Queue
    
    Dummy_App -->|Log / Event Uretir| K8s_API
```

## Uygulama Mantığı (Application Flow)

```mermaid
flowchart TD
    Start([Uygulama Baslatma]) --> Init_K8s[K8s Client Baglantisi]
    Init_K8s --> Leader_Election{Leader Secildi mi?}
    
    Leader_Election -- Hayir --> Wait_Leader[Leader Olmayi Bekle]
    Wait_Leader --> Leader_Election
    
    Leader_Election -- Evet --> Loop_Start((Dongu Basi))
    
    subgraph Periyodik_Kontrol [Periyodik Kontrol Dongusu]
        Loop_Start --> Check_Prom[Prometheus Hata Metrikleri]
        Loop_Start --> Check_K8s[K8s Pod Eventleri]
        Loop_Start --> Check_Node[Node Kaynak Limitleri]
        
        Check_Prom --> Decision_Hata{Hata Var mi?}
        Check_K8s --> Decision_Hata
        Check_Node --> Decision_Limit{Limit Asildi mi?}
        
        Decision_Hata -- Evet --> Restart_Pod[Arizali Podu Yeniden Baslat]
        Decision_Hata -- Hayir --> Wait[Bekle]
        
        Decision_Limit -- Evet --> Create_Event[Redis Kuyruguna Event At]
        Decision_Limit -- Hayir --> Wait
        
        Restart_Pod --> Wait
        Create_Event --> Wait
    end
    
    Wait --> Loop_Start
```

## Gereksinimler
* Docker Desktop
* `kind`, `kubectl`, `helm`, `go` CLI araçları

## Hızlı Başlangıç ve Kurulum (Deployment)

1. **Altyapının ve Cluster'ın Hazırlanması:**
   Aşağıdaki standart komutlarla cluster oluşturulur ve resmi Helm Chart'ları kullanılarak Prometheus, ELK ve Redis servisleri kurulur:
   ```bash
   kind create cluster --name sre-case
   helm repo add bitnami [https://charts.bitnami.com/bitnami](https://charts.bitnami.com/bitnami)
   helm install redis bitnami/redis --namespace queue --create-namespace --set architecture=standalone
   ```
   *(Not: Prometheus ve ELK kurulumları da ilgili resmi Helm repoları eklenerek cluster'a default ayarlarla dahil edilmiştir).*

2. **Test Uygulamasının Dağıtılması:**
   Sistemin hata yakalama kabiliyetini test etmek amacıyla her 15 saniyede bir `CRITICAL_APP_FAILURE` şeklinde JSON hata logu basan uygulama ayağa kaldırılır:
   ```bash
   kubectl apply -f dummy-app.yaml
   ```

3. **SRE Controller'ın Yayına Alınması:**
   Yazdığımız Go uygulaması, multi-stage Dockerfile ile optimize edilerek derlenir, imaj cluster'a yüklenir ve en az yetki prensibine (Least Privilege RBAC) uygun kısıtlı rol tanımlarıyla (ServiceAccount, ClusterRole) deploy edilir:
   ```bash
   kubectl apply -f controller-deployment.yaml
   ```

4. **Otomatik İyileştirme (Auto-Healing) Sürecinin İzlenmesi:**
   Yazdığımız denetleyicinin hatayı canlı olarak nasıl yakalayıp pod'u saniyeler içinde restart ettiğini şu komutla izleyebilirsiniz:
   ```bash
   kubectl logs -l app=sre-controller -f
   ```