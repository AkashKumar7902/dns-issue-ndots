## 1) Enable CoreDNS query logs (so you can SEE the search-path retries)

Run:

```bash
kubectl -n kube-system edit configmap coredns
```

In the `Corefile`, add a `log` line (if it’s not already present). Typical Corefile becomes like:

```txt
.:53 {
    errors
    health
    ready
    log
    kubernetes cluster.local in-addr.arpa ip6.arpa {
        pods insecure
        fallthrough in-addr.arpa ip6.arpa
    }
    forward . /etc/resolv.conf
    cache 30
    loop
    reload
    loadbalance
}
```

Then restart CoreDNS:

```bash
kubectl -n kube-system rollout restart deployment coredns
```

---

## 2) Build and run

```bash
docker build -t ndots-demo:local .
kind load docker-image ndots-demo:local
kubectl apply -f k8s.yaml
kubectl -n ndots-demo rollout status deploy/upstream
kubectl -n ndots-demo rollout status deploy/client
```

---

## 3) Reproduce the ndots/search-path behavior

### A) Watch CoreDNS logs

```bash
kubectl -n kube-system logs -l k8s-app=kube-dns -f --since=2m
```

### B) Port-forward client and run probe

```bash
kubectl -n ndots-demo port-forward svc/client 8080:8080
curl -s http://localhost:8080/probe | jq .
```

### C) Verify pod resolv.conf (shows search list + ndots)

```bash
kubectl -n ndots-demo exec deploy/client -- cat /etc/resolv.conf
```

You should see something like:

* `search ndots-demo.svc.cluster.local svc.cluster.local cluster.local`
* `options ndots:5`

### What you should observe in CoreDNS logs

When the client requests:

* `upstream.ndots-demo.svc.cluster.local` (4 dots, **no trailing dot**, `ndots:5`)

the resolver will often try these first (order varies slightly by resolver behavior):

* `upstream.ndots-demo.svc.cluster.local.ndots-demo.svc.cluster.local`
* `upstream.ndots-demo.svc.cluster.local.svc.cluster.local`
* `upstream.ndots-demo.svc.cluster.local.cluster.local`
* finally `upstream.ndots-demo.svc.cluster.local`

But when it requests:

* `upstream.ndots-demo.svc.cluster.local.` (**trailing dot**)

it skips search suffix expansion and goes straight to the absolute name.
