package kubernetes

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mcp-platform/manager/internal/runtime"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Logs returns the tail of one Pod's log for the instance.
func (d *Driver) Logs(ctx context.Context, id string, options runtime.LogsOptions) (runtime.LogsResult, error) {
	clientset, err := d.clientset()
	if err != nil {
		return runtime.LogsResult{}, err
	}
	lines := int64(options.Lines)
	if lines < 1 {
		lines = 300
	}
	pods, err := clientset.CoreV1().Pods(d.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: instanceLabel + "=" + id,
	})
	if err != nil {
		return runtime.LogsResult{}, fmt.Errorf("listing pods of %s: %w", id, err)
	}
	if len(pods.Items) == 0 {
		return runtime.LogsResult{Missing: true}, nil
	}
	limitBytes := int64(runtime.MaxLogBytes)
	podLogOptions := &corev1.PodLogOptions{TailLines: &lines, LimitBytes: &limitBytes}
	if options.Since != "" {
		// The Pod log API takes either a relative number of seconds or an
		// absolute timestamp; routing by shape keeps a bad `since` value from
		// being silently ignored.
		if relativeSincePattern.MatchString(options.Since) {
			if seconds, ok := relativeSinceSeconds(options.Since); ok {
				podLogOptions.SinceSeconds = &seconds
			}
		} else if parsed, parseErr := time.Parse(time.RFC3339, options.Since); parseErr == nil {
			podLogOptions.SinceTime = &metav1.Time{Time: parsed}
		}
	}
	stream, err := clientset.CoreV1().Pods(d.namespace).GetLogs(pickLogPod(pods.Items).Name, podLogOptions).Stream(ctx)
	if apierrors.IsNotFound(err) {
		return runtime.LogsResult{Missing: true}, nil
	}
	if err != nil {
		return runtime.LogsResult{}, fmt.Errorf("opening pod logs of %s: %w", id, err)
	}
	defer stream.Close()
	data, err := runtime.ReadLogOutput(stream)
	if err != nil {
		return runtime.LogsResult{}, fmt.Errorf("reading logs of %s: %w", id, err)
	}
	return runtime.LogsResult{Lines: runtime.SplitLogLines(string(data))}, nil
}

// pickLogPod prefers a Pod that is running; otherwise the first one.
func pickLogPod(items []corev1.Pod) corev1.Pod {
	for index := range items {
		if items[index].Status.Phase == corev1.PodRunning {
			return items[index]
		}
	}
	return items[0]
}

// relativeSincePattern matches the relative durations the Pod log API accepts.
var relativeSincePattern = regexp.MustCompile(`^(\d+)([smh])$`)

// relativeSinceSeconds converts "30s"/"5m"/"1h" into seconds.
func relativeSinceSeconds(value string) (int64, bool) {
	match := relativeSincePattern.FindStringSubmatch(strings.ToLower(strings.TrimSpace(value)))
	if match == nil {
		return 0, false
	}
	amount, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil {
		return 0, false
	}
	switch match[2] {
	case "s":
		return amount, true
	case "m":
		return amount * 60, true
	default:
		return amount * 3600, true
	}
}
