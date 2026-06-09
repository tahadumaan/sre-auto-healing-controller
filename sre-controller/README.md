# Kubernetes SRE Auto-Healing Controller (Otomatik İyileştirme Denetleyicisi)

[span_22](start_span)Bu proje, Go (Golang) diliyle yazılmış özel bir Kubernetes controller (denetleyici) uygulamasıdır[span_22](end_span). [span_23](start_span)[span_24](start_span)Cluster'ı sürekli olarak izler, pod loglarındaki ve event'lerindeki spesifik uygulama hatalarını yakalar[span_23](end_span)[span_24](end_span) [span_25](start_span)[span_26](start_span)ve arızalı pod'ları otomatik olarak yeniden başlatır[span_25](end_span)[span_26](end_span) (auto-remediation/auto-healing). [span_27](start_span)Ayrıca, node kaynak limitlerini denetleyerek limitler zorlandığında bir mesaj kuyruğuna (Redis) uyarı event'leri fırlatır[span_27](end_span).

## Mimari ve Tasarım Kararları

* **[span_28](start_span)Altyapı (Infrastructure):** Yerel ortamda kolayca ayağa kaldırılabilen, hafif ve taşınabilir bir Kubernetes ortamı sağlamak amacıyla `kind` veya `minikube`[span_28](end_span) (bu projede `kind` tercih edilmiştir) kullanılmıştır.
* **[span_29](start_span)Gözlemlenebilirlik (Monitoring & Logging):** Sistem metriklerini toplamak[span_29](end_span) [span_30](start_span)için endüstri standardı olan `kube-prometheus-stack` kurulmuştur[span_30](end_span). [span_31](start_span)Pod'ların ürettiği JSON formatındaki logları merkezi bir yerde toplamak ve anlamlandırmak için ELK Stack (Elasticsearch, Kibana, Fluent-bit) mimarisi kurgulanmıştır[span_31](end_span).
* **[span_32](start_span)Mesaj Kuyruğu (Message Queue):** Node limit uyarısı event'lerini hızlı ve hafif bir şekilde kuyruğa eklemek amacıyla[span_32](end_span) standalone (tekil) bir **Redis** instance'ı konumlandırılmıştır.
* **[span_33](start_span)Controller Mantığı (Go):** Projede OperatorSDK[span_33](end_span) [span_34](start_span)gibi ağır framework'ler yerine, Kubernetes API'si ile en yalın ve doğrudan etkileşimi kurmak, aynı zamanda Go standart paket yapısı ve core pratiklerine bağlı kalmak[span_34](end_span) [span_35](start_span)adına resmi `client-go` kütüphanesi[span_35](end_span) kullanılmıştır.
* **[span_36](start_span)Eşzamanlılık ve Dağıtık Sistem Yönetimi (Concurrency):** Uygulama cluster içinde birden fazla instance[span_36](end_span) olarak çalışacak şekilde tasarlanmıştır. Aynı anda çalışan iki controller'ın aynı pod'a mükerrer müdahale etmesini (race condition) engellemek amacıyla, Kubernetes API'sinin yerleşik **Leader Election** (`resourcelock/leases`) mekanizması Go kodu içinde aktif edilmiştir.

## Sistem Mimarisi ve Akış Diyagramı

\`\`\`mermaid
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
\`\`\`

## Uygulama Mantığı (Application Flow)

\`\`\`mermaid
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
\`\`\`

## Gereksinimler
* Docker Desktop veya OrbStack
* `kind`, `kubectl`, `helm`, `go` CLI araçları

## Hızlı Başlangıç ve Kurulum (Deployment)

1. **Altyapının ve Cluster'ın Hazırlanması:**
   [span_37](start_span)Aşağıdaki standart komutlarla cluster oluşturulur[span_37](end_span) [span_38](start_span)ve resmi Helm Chart'ları kullanılarak Prometheus[span_38](end_span)[span_39](start_span), ELK[span_39](end_span) ve Redis servisleri kurulur:
   \`\`\`bash
   kind create cluster --name sre-case
   helm repo add bitnami https://charts.bitnami.com/bitnami
   helm install redis bitnami/redis --namespace queue --create-namespace --set architecture=standalone
   \`\`\`
   *(Not: Prometheus ve ELK kurulumları da ilgili resmi Helm repoları eklenerek cluster'a default ayarlarla dahil edilmiştir).*

2. **Test Uygulamasının Dağıtılması:**
   [span_40](start_span)Sistemin hata yakalama kabiliyetini test etmek amacıyla her 15 saniyede bir `CRITICAL_APP_FAILURE` şeklinde JSON hata logu basan uygulama ayağa kaldırılır[span_40](end_span):
   \`\`\`bash
   kubectl apply -f dummy-app.yaml
   \`\`\`

3. **SRE Controller'ın Yayına Alınması:**
   [span_41](start_span)Yazdığımız Go uygulaması, multi-stage Dockerfile ile optimize edilerek derlenir, imaj cluster'a yüklenir ve en az yetki prensibine (Least Privilege RBAC)[span_41](end_span) uygun kısıtlı rol tanımlarıyla (ServiceAccount, ClusterRole) deploy edilir:
   \`\`\`bash
   kubectl apply -f controller-deployment.yaml
   \`\`\`

4. **Otomatik İyileştirme (Auto-Healing) Sürecinin İzlenmesi:**
   [span_42](start_span)[span_43](start_span)Yazdığımız denetleyicinin hatayı canlı olarak nasıl yakalayıp pod'u saniyeler içinde restart ettiğini[span_42](end_span)[span_43](end_span) şu komutla izleyebilirsiniz:
   \`\`\`bash
   kubectl logs -l app=sre-controller -f
   \`\`\`