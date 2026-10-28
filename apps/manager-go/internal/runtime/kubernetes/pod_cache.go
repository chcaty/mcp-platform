package kubernetes

import (
	"context"
	"fmt"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/tools/cache"
)

const (
	podInstanceIndex      = "mcp-instance"
	initialPodSyncTimeout = 3 * time.Second
)

type podCache struct {
	informer cache.SharedIndexInformer
	ctx      context.Context
	changes  chan struct{}
	done     chan struct{}
	stop     func()
}

// StartPodCache shares one namespace-scoped List/Watch across all MCP instances.
// The caller owns its lifetime and must call stop to join the informer before
// releasing the stores used by topology reconciliation. Starting does not wait
// for the API server; unsynchronized reads return an error instead of an empty set.
func (d *Driver) StartPodCache(ctx context.Context) (<-chan struct{}, func(), error) {
	d.podCacheMu.Lock()
	defer d.podCacheMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if d.podCache != nil {
		if err := d.podCache.ctx.Err(); err != nil {
			return nil, nil, fmt.Errorf("pod topology cache stopped: %w", err)
		}
		return d.podCache.changes, d.podCache.stop, nil
	}
	client, err := d.clientset()
	if err != nil {
		return nil, nil, err
	}
	watchCtx, cancel := context.WithCancel(ctx)
	observer := &podCache{ctx: watchCtx, changes: make(chan struct{}, 1), done: make(chan struct{})}
	listing := &cache.ListWatch{
		ListWithContextFunc: func(ctx context.Context, options metav1.ListOptions) (k8sruntime.Object, error) {
			options.LabelSelector = instanceLabel
			return client.CoreV1().Pods(d.namespace).List(ctx, options)
		},
		WatchFuncWithContext: func(ctx context.Context, options metav1.ListOptions) (watch.Interface, error) {
			options.LabelSelector = instanceLabel
			return client.CoreV1().Pods(d.namespace).Watch(ctx, options)
		},
	}
	observer.informer = cache.NewSharedIndexInformer(cache.ToListWatcherWithWatchListSemantics(listing, client), &corev1.Pod{}, 0,
		cache.Indexers{podInstanceIndex: func(value any) ([]string, error) {
			pod, ok := value.(*corev1.Pod)
			if !ok {
				return nil, fmt.Errorf("unexpected Pod cache object %T", value)
			}
			if id := pod.Labels[instanceLabel]; id != "" {
				return []string{id}, nil
			}
			return nil, nil
		}})
	_, err = observer.informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc: func(any) { observer.signal() },
		UpdateFunc: func(old, new any) {
			before, oldOK := old.(*corev1.Pod)
			after, newOK := new.(*corev1.Pod)
			if !oldOK || !newOK || topologyState(before) != topologyState(after) {
				observer.signal()
			}
		},
		DeleteFunc: func(any) { observer.signal() },
	})
	if err != nil {
		cancel()
		return nil, nil, err
	}
	observer.stop = sync.OnceFunc(func() { cancel(); <-observer.done })
	d.podCache = observer
	go func() {
		defer close(observer.done)
		var workers sync.WaitGroup
		workers.Go(func() { observer.informer.RunWithContext(watchCtx) })
		workers.Go(func() {
			if cache.WaitForCacheSync(watchCtx.Done(), observer.informer.HasSynced) {
				observer.signal()
			}
		})
		workers.Wait()
	}()
	return observer.changes, observer.stop, nil
}

func (p *podCache) signal() {
	select {
	case p.changes <- struct{}{}:
	default:
	}
}

// cachedPods falls back to direct listing only when no observer was started.
// A disconnected observer retains its last synchronized cache until client-go
// reconnects; cancellation or incomplete initial synchronization remains unknown.
func (d *Driver) cachedPods(ctx context.Context, id string) ([]corev1.Pod, bool, error) {
	d.podCacheMu.Lock()
	observer := d.podCache
	d.podCacheMu.Unlock()
	if observer == nil {
		return nil, false, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, true, err
	}
	if err := observer.ctx.Err(); err != nil {
		return nil, true, err
	}
	if !observer.informer.HasSynced() {
		waitCtx, cancel := context.WithTimeout(ctx, initialPodSyncTimeout)
		stop := context.AfterFunc(observer.ctx, cancel)
		synced := cache.WaitForCacheSync(waitCtx.Done(), observer.informer.HasSynced)
		waitErr := waitCtx.Err()
		stop()
		cancel()
		if !synced {
			return nil, true, fmt.Errorf("pod topology cache has not synchronized: %w", waitErr)
		}
	}
	objects, err := observer.informer.GetIndexer().ByIndex(podInstanceIndex, id)
	if err != nil {
		return nil, true, err
	}
	pods := make([]corev1.Pod, 0, len(objects))
	for _, object := range objects {
		pods = append(pods, *object.(*corev1.Pod))
	}
	return pods, true, nil
}

type podTopologyState struct {
	instance, name, ip string
	phase              corev1.PodPhase
	ready, terminating bool
}

func topologyState(pod *corev1.Pod) podTopologyState {
	state := podTopologyState{instance: pod.Labels[instanceLabel], name: pod.Name, ip: pod.Status.PodIP, phase: pod.Status.Phase, terminating: !pod.DeletionTimestamp.IsZero()}
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
			state.ready = true
			break
		}
	}
	return state
}
