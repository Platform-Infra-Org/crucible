package labs

import (
	"errors"
	"fmt"
	"net/netip"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

const (
	HostedContext     = "crucible-hosted" // the cluster context a hosted lab runs under
	toolboxContainer  = "toolbox"
	installerName     = "vcluster-installer"
	controlLabel      = "crucible.io/part" // value "control": pods that may reach the host API
	toolboxKubeconfig = "/tmp/kubeconfig"  // the trainee's copy of the vCluster's kubeconfig
)

type hostedObjects struct {
	Namespace           *corev1.Namespace
	Quota, Reserved     *corev1.ResourceQuota
	Limits              *corev1.LimitRange
	Network, ControlAPI *networkingv1.NetworkPolicy
	InstallerSA         *corev1.ServiceAccount
	InstallerBinding    *rbacv1.RoleBinding
	Installer, Toolbox  *corev1.Pod
}

// newHostedObjects builds everything a hosted cluster lab runs in on Crucible's own cluster (spec §1, "What runs in
// lab-<id>"). api is the host API endpoint the control pods may reach; releases is the space-joined chart names.
// Pod Security "baseline" is enforced even on a dev cluster that runs workspace labs privileged: nothing hosted needs it.
func newHostedObjects(id, toolboxImage string, api netip.AddrPort, releases string, res Resources) (hostedObjects, error) {
	if !validLabID(id) {
		return hostedObjects{}, fmt.Errorf("invalid lab id %q", id)
	}
	if !api.IsValid() || api.Addr().IsUnspecified() || !api.Addr().Is4() || api.Port() == 0 {
		return hostedObjects{}, errors.New("the host API endpoint must be a specific IPv4 address and port")
	}
	ns := labNamespace(id)
	meta := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Name: name, Namespace: ns, Labels: map[string]string{labLabel: id}}
	}
	nsLabels := map[string]string{labLabel: id, "pod-security.kubernetes.io/enforce": "baseline"}
	q := func(s string) resource.Quantity { return resource.MustParse(s) }
	tcp := ptr.To(corev1.ProtocolTCP)
	nonRoot := func() *corev1.SecurityContext {
		return &corev1.SecurityContext{RunAsNonRoot: ptr.To(true), RunAsUser: ptr.To(int64(65532)), RunAsGroup: ptr.To(int64(65532)),
			AllowPrivilegeEscalation: ptr.To(false), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
	}

	installerMeta := meta(installerName)
	installerMeta.Labels[controlLabel] = "control"
	// The kubeconfig names the service as vc.<ns>: the vCluster's certificate covers vc and vc.<ns>, not vc.<ns>.svc.
	installCmd := fmt.Sprintf(`helm upgrade --install vc "$VCLUSTER_CHART" -n %s -f /opt/crucible/vcluster/values.yaml --set exportKubeConfig.server=https://vc.%s:443 --wait --timeout 5m`, ns, ns)
	installer := &corev1.Pod{ObjectMeta: installerMeta, Spec: corev1.PodSpec{
		ServiceAccountName:    installerName,
		RestartPolicy:         corev1.RestartPolicyNever,
		ActiveDeadlineSeconds: ptr.To(int64(600)),
		InitContainers:        []corev1.Container{imdsGuardContainer()},
		SecurityContext:       &corev1.PodSecurityContext{FSGroup: ptr.To(int64(65532))},
		Containers: []corev1.Container{{
			Name: "installer", Image: toolboxImage, Command: []string{"sh", "-c", installCmd},
			Env:                      []corev1.EnvVar{{Name: "HOME", Value: "/tmp"}}, // helm's cache
			SecurityContext:          nonRoot(),
			TerminationMessagePolicy: corev1.TerminationMessageFallbackToLogsOnError,
		}},
	}}

	// The vCluster's kubeconfig is a read-only secret with no namespace. The trainee gets a copy of their own, as on
	// their laptop: writable, pointed at the lab's namespace. Ready once it is in place.
	kubeconfigCmd := fmt.Sprintf(`umask 077 && cp /vcluster/config %[1]s.new && KUBECONFIG=%[1]s.new kubectl config set-context --current --namespace %[2]s >/dev/null && mv %[1]s.new %[1]s && exec sleep infinity`, toolboxKubeconfig, ns)
	toolbox := &corev1.Pod{ObjectMeta: meta(labPod), Spec: corev1.PodSpec{
		RestartPolicy:                corev1.RestartPolicyNever,
		AutomountServiceAccountToken: ptr.To(false),
		EnableServiceLinks:           ptr.To(false),
		InitContainers:               []corev1.Container{imdsGuardContainer()},
		SecurityContext:              &corev1.PodSecurityContext{FSGroup: ptr.To(int64(65532))},
		Containers: []corev1.Container{{
			Name: toolboxContainer, Image: toolboxImage, Command: []string{"sh", "-c", kubeconfigCmd},
			ReadinessProbe: &corev1.Probe{PeriodSeconds: 1,
				ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"test", "-s", toolboxKubeconfig}}}},
			Env: []corev1.EnvVar{
				{Name: "KUBECONFIG", Value: toolboxKubeconfig},
				{Name: "LAB_NAMESPACE", Value: ns},
				{Name: "LAB_ID", Value: id},
				{Name: "LAB_RELEASES", Value: releases},
				{Name: "CRUCIBLE_CONTEXT", Value: "crucible"},
				{Name: "HOME", Value: "/tmp"},
			},
			VolumeMounts:    []corev1.VolumeMount{{Name: "lab", MountPath: "/lab"}, {Name: "vcluster", MountPath: "/vcluster", ReadOnly: true}},
			SecurityContext: nonRoot(),
		}},
		Volumes: []corev1.Volume{
			{Name: "lab", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
			{Name: "vcluster", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: "vc-vc"}}},
		},
	}}

	return hostedObjects{
		Namespace: &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: nsLabels}},
		Quota: &corev1.ResourceQuota{ObjectMeta: meta("lab-quota"), Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{
			corev1.ResourcePods: *resource.NewQuantity(res.Pods, resource.DecimalSI), corev1.ResourceServices: q("30"),
			corev1.ResourceServicesLoadBalancers: q("0"), corev1.ResourceServicesNodePorts: q("0"),
			corev1.ResourcePersistentVolumeClaims: q("5"), corev1.ResourceRequestsStorage: res.Storage,
			corev1.ResourceRequestsCPU: res.CPU, corev1.ResourceRequestsMemory: res.Memory,
			corev1.ResourceLimitsCPU: res.CPULimit, corev1.ResourceLimitsMemory: res.MemoryLimit, corev1.ResourceLimitsEphemeralStorage: q("20Gi"),
		}}},
		Reserved: reservedPriorities(ns, id),
		Limits: &corev1.LimitRange{ObjectMeta: meta("lab-limits"), Spec: corev1.LimitRangeSpec{Limits: []corev1.LimitRangeItem{{
			Type:           corev1.LimitTypeContainer,
			Default:        corev1.ResourceList{corev1.ResourceCPU: q("500m"), corev1.ResourceMemory: q("512Mi")},
			DefaultRequest: corev1.ResourceList{corev1.ResourceCPU: q("50m"), corev1.ResourceMemory: q("64Mi")},
			Max:            corev1.ResourceList{corev1.ResourceCPU: q("2"), corev1.ResourceMemory: q("2Gi")},
		}}}},
		Network: &networkingv1.NetworkPolicy{ObjectMeta: meta("lab-default-deny"), Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Ingress:     []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}}}},
			Egress: []networkingv1.NetworkPolicyEgressRule{
				{To: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}}},
				dnsEgress(),
				{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0", Except: blockedEgress}}}},
			},
		}},
		ControlAPI: &networkingv1.NetworkPolicy{ObjectMeta: meta("lab-control-api"), Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{controlLabel: "control"}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress: []networkingv1.NetworkPolicyEgressRule{{
				To:    []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: api.Addr().String() + "/32"}}},
				Ports: []networkingv1.NetworkPolicyPort{{Protocol: tcp, Port: ptr.To(intstr.FromInt32(int32(api.Port())))}},
			}},
		}},
		InstallerSA: &corev1.ServiceAccount{ObjectMeta: meta(installerName)},
		InstallerBinding: &rbacv1.RoleBinding{ObjectMeta: meta(installerName),
			RoleRef:  rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: "crucible-vcluster"},
			Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: installerName, Namespace: ns}}},
		Installer: installer,
		Toolbox:   toolbox,
	}, nil
}
