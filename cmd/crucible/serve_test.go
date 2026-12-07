package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"crucible/internal/awscloud"
	"crucible/internal/labs"
	"crucible/internal/pricing"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func noPrices(context.Context) (pricing.Lookup, error) { return nil, pricing.ErrStale }

// real labs: the variables every real aws lab install sets (deploy/aws/labs outputs).
var real = map[string]string{"CRUCIBLE_AWS_LAB_ROLE_ARN": "lab", "CRUCIBLE_AWS_OPS_ROLE_ARN": "ops", "CRUCIBLE_AWS_PLAN_ROLE_ARN": "plan",
	"CRUCIBLE_AWS_EXPORT_BUCKET": "exports", "CRUCIBLE_AWS_EXPORT_NAME": "crucible-labs",
	"CRUCIBLE_AWS_SPEND_SOURCE": "budget", "CRUCIBLE_AWS_BUDGET_NAME": "b"}

func without(k string) map[string]string {
	m := map[string]string{}
	for a, b := range real {
		if a != k {
			m[a] = b
		}
	}
	return m
}

// Without the plan role there is no estimate, and an export bucket needs its name: refuse to start, naming it.
func TestAWSSetupNeedsThePlanRoleAndExport(t *testing.T) {
	newCloud := func(context.Context, awscloud.Config) (awscloud.Cloud, error) { return &awscloud.Fake{}, nil }
	for _, k := range []string{"CRUCIBLE_AWS_PLAN_ROLE_ARN", "CRUCIBLE_AWS_EXPORT_NAME"} {
		_, _, err := awsSetup(context.Background(), "1", &labs.AWSRunner{StateBucket: "b", StateRegion: "eu-west-1"}, labs.FixedRates{},
			envOf(without(k)), newCloud, noPrices)
		if err == nil || !strings.Contains(err.Error(), k) {
			t.Errorf("missing %s must refuse to start, naming it: %v", k, err)
		}
	}
}

// A lab account without a billing export (labs-init --billing-export=false) still runs real labs: billed spend is off.
func TestAWSSetupWithoutABillingExport(t *testing.T) {
	var got awscloud.Config
	newCloud := func(_ context.Context, c awscloud.Config) (awscloud.Cloud, error) {
		got = c
		return &awscloud.Fake{}, nil
	}
	env := without("CRUCIBLE_AWS_EXPORT_BUCKET")
	delete(env, "CRUCIBLE_AWS_EXPORT_NAME")
	if _, _, err := awsSetup(context.Background(), "1", &labs.AWSRunner{StateBucket: "b", StateRegion: "eu-west-1"}, labs.FixedRates{},
		envOf(env), newCloud, noPrices); err != nil || got.ExportBucket != "" || got.PlanRoleARN != "plan" {
		t.Fatalf("real labs start without an export: %+v %v", got, err)
	}
	if !noBillingExport("1", envOf(env)) || noBillingExport("1", envOf(real)) || noBillingExport("dryrun", envOf(nil)) {
		t.Fatal("billed spend is off only for real labs without an export bucket (a dry run reads its fake's costs)")
	}
}

// A dry run prices aws labs from CRUCIBLE_DEV_LAB_USD_PER_HOUR and never downloads the price list.
func TestDryRunPricesFromDevRates(t *testing.T) {
	rates := labs.FixedRates{"cloud-heat": 0.04}
	est, fetch, err := awsSetup(context.Background(), "dryrun", &labs.AWSRunner{}, rates, envOf(nil), nil, noPrices)
	if fr, ok := est.(labs.FixedRates); err != nil || !ok || fr["cloud-heat"] != 0.04 {
		t.Fatalf("dryrun estimator: %T %v %v", est, est, err)
	}
	if fetch != nil {
		t.Fatal("a dry run never constructs a price fetcher")
	}
}

// The dry-run fixture prices what the fake apply leaves in state (a t3.nano with an 8 GiB gp3 root and a bucket), in
// the regions the examples use, so metering works in a dry run.
func TestDryRunFixturePricesTheFakeApply(t *testing.T) {
	snap := pricing.Snapshot{}
	for _, r := range pricing.Fixture() {
		snap[[3]string{r.Service, r.Region, r.Key}] = r.USD
	}
	for _, region := range []string{"eu-west-1", "us-east-1"} {
		fake := &awscloud.Fake{}
		fake.SimulateApply(region, awscloud.Session{LabID: "abc"})
		st, err := fake.ReadState(context.Background(), "", "", "labs/abc.tfstate")
		if err != nil {
			t.Fatal(err)
		}
		res, err := pricing.FromState(st)
		if err != nil {
			t.Fatal(err)
		}
		if b, err := pricing.PriceAWS(res, region, nil, nil, snap); err != nil || b.HourlyUSD <= 0 {
			t.Fatalf("%s: %+v %v", region, b, err)
		}
	}
}

// Real aws labs are priced by Crucible from a read-only terraform plan run with the plan role.
func TestRealAWSLabsEstimateFromATerraformPlan(t *testing.T) {
	var got awscloud.Config
	newCloud := func(_ context.Context, c awscloud.Config) (awscloud.Cloud, error) {
		got = c
		return &awscloud.Fake{}, nil
	}
	ar := &labs.AWSRunner{StateBucket: "b", StateRegion: "eu-west-1"}
	est, fetch, err := awsSetup(context.Background(), "1", ar, labs.FixedRates{}, envOf(real), newCloud, noPrices)
	te, ok := est.(*labs.TerraformEstimator)
	if err != nil || !ok || te.Plan != labs.Planner(ar) || te.Prices == nil {
		t.Fatalf("the terraform estimator plans with the aws runner: %T %v", est, err)
	}
	if got.LabRoleARN != "lab" || got.OpsRoleARN != "ops" || got.PlanRoleARN != "plan" ||
		got.ExportBucket != "exports" || got.ExportPrefix != "cur" || got.ExportName != "crucible-labs" || got.ExportRegion != "eu-west-1" {
		t.Fatalf("roles and export (prefix defaults to cur; the export bucket is in the labs stack's region): %+v", got)
	}
	if got.SpendSource != "budget" || got.BudgetName != "b" {
		t.Fatalf("where the account's bill is read: %+v", got)
	}
	if fetch == nil || fetch.Base != "https://pricing.us-east-1.amazonaws.com" {
		t.Fatalf("real labs refresh prices from the public AWS Price List: %+v", fetch)
	}
	if _, err := te.Prices(context.Background()); err != pricing.ErrStale {
		t.Fatalf("prices come from the store: %v", err)
	}
}

func TestDryrunNeverConstructsTheSDKClient(t *testing.T) {
	ar := &labs.AWSRunner{}
	_, _, err := awsSetup(context.Background(), "dryrun", ar, labs.FixedRates{}, envOf(nil),
		func(context.Context, awscloud.Config) (awscloud.Cloud, error) {
			t.Fatal("dryrun called the real AWS client constructor")
			return nil, nil
		}, noPrices)
	if _, fake := ar.Cloud.(*awscloud.Fake); err != nil || !fake || ar.DryRun == nil {
		t.Fatalf("dryrun runs on the fake cloud: %T %v", ar.Cloud, err)
	}
}

func TestDryRunHasAnAccountBill(t *testing.T) {
	ar := &labs.AWSRunner{}
	if _, _, err := awsSetup(context.Background(), "dryrun", ar, labs.FixedRates{}, envOf(nil), nil, noPrices); err != nil {
		t.Fatal(err)
	}
	if v, err := ar.Cloud.AccountSpend(context.Background()); err != nil || v != 12.34 {
		t.Fatalf("the Ledger's account line has a figure in a dry run: %v %v", v, err)
	}
}

// Leaked lab credentials live up to an hour after End; an hourly reaper bounds their leftovers at about 2 h.
// Cost ingestion lists and reads S3 files, so it stays at 6 h. jobs.New makes each one unique per its period.
func TestReaperRunsHourlyBilledCostsEverySixHours(t *testing.T) {
	every := map[string]time.Duration{}
	for _, p := range periodicJobs() {
		every[p.Args.Kind()] = p.Every
	}
	if every[labs.ReapArgs{}.Kind()] != time.Hour || every[labs.CostArgs{}.Kind()] != 6*time.Hour ||
		every[labs.SweepArgs{}.Kind()] != 15*time.Second || every[labs.BudgetArgs{}.Kind()] != 5*time.Minute ||
		every[labs.PriceArgs{}.Kind()] != 7*24*time.Hour {
		t.Fatalf("periodic jobs: %v", every)
	}
}

func TestPreviewGuard(t *testing.T) {
	tok := strings.Repeat("a", 48)
	base := map[string]string{"CRUCIBLE_PREVIEW_TOKEN": tok, "CRUCIBLE_PUBLIC_URL": "http://localhost:8090"}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for a, b := range base {
			m[a] = b
		}
		m[k] = v
		return m
	}
	for name, tc := range map[string]struct {
		env     map[string]string
		wantErr bool
	}{
		"ok":               {base, false},
		"no token is off":  {map[string]string{"OIDC_ISSUER": "https://idp"}, false},
		"public url unset": {with("CRUCIBLE_PUBLIC_URL", ""), true},
		"non-loopback":     {with("CRUCIBLE_PUBLIC_URL", "http://crucible.example.com"), true},
		"https":            {with("CRUCIBLE_PUBLIC_URL", "https://localhost"), true},
		"oidc issuer set":  {with("OIDC_ISSUER", "https://idp"), true},
		"oidc client set":  {with("OIDC_CLIENT_ID", "x"), true},
		"oidc secret set":  {with("OIDC_CLIENT_SECRET", "x"), true},
		"oidc discovery":   {with("OIDC_DISCOVERY_URL", "http://kc"), true},
	} {
		err := previewGuard(envOf(tc.env))
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err=%v wantErr=%v", name, err, tc.wantErr)
		}
	}
}

func TestCommaList(t *testing.T) {
	for in, want := range map[string]string{"": "[]", "subnet-a": "[subnet-a]", " subnet-a , subnet-b ,": "[subnet-a subnet-b]"} {
		if got := fmt.Sprint(commaList(in)); got != want {
			t.Errorf("commaList(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestHostedClusterLabsNeedToolboxAndLabCluster(t *testing.T) {
	kube := &labs.ClusterRunner{}
	for _, c := range []struct {
		img  string
		kube *labs.ClusterRunner
	}{{"", kube}, {"toolbox:1", nil}, {"", nil}} {
		if _, err := clusterLabRunner(nil, c.img, c.kube, true); err == nil ||
			err.Error() != "CRUCIBLE_HOSTED_CLUSTER_LABS needs CRUCIBLE_TOOLBOX_IMAGE and CRUCIBLE_LAB_CLUSTER=1" {
			t.Fatalf("img %q kube %v: %v", c.img, c.kube != nil, err)
		}
	}
	if cr, err := clusterLabRunner(nil, "", kube, false); cr != nil || err != nil {
		t.Fatalf("no toolbox: %v %v", cr, err)
	}
	cr, err := clusterLabRunner(nil, "toolbox:1", kube, false)
	if err != nil || cr.Hosted != nil || cr.Kube != kube { // off: Kube still ends hosted labs left from before
		t.Fatalf("hosted off: %+v %v", cr, err)
	}
	if cr, err = clusterLabRunner(nil, "toolbox:1", kube, true); err != nil || cr.Hosted == nil || cr.Hosted.Kube != kube || cr.Hosted.Toolbox != "toolbox:1" {
		t.Fatalf("hosted on: %+v %v", cr, err)
	}
}

func TestHostedMaxLabs(t *testing.T) {
	for in, want := range map[string]int{"": 3, "1": 1, "7": 7} {
		if n, err := hostedMaxLabs(in); err != nil || n != want {
			t.Errorf("%q: %d %v", in, n, err)
		}
	}
	for _, bad := range []string{"0", "-2", "2.5", "three", " 3"} {
		if _, err := hostedMaxLabs(bad); err == nil || err.Error() != "CRUCIBLE_HOSTED_CLUSTER_MAX_LABS must be a positive whole number" {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestHostedMaxNamespaceLabs(t *testing.T) {
	for in, want := range map[string]int{"": 8, "1": 1, "12": 12} {
		if n, err := hostedMaxNamespaceLabs(in); err != nil || n != want {
			t.Errorf("%q: %d %v", in, n, err)
		}
	}
	for _, bad := range []string{"0", "-2", "2.5", "x"} {
		if _, err := hostedMaxNamespaceLabs(bad); err == nil || err.Error() != "CRUCIBLE_HOSTED_CLUSTER_MAX_NAMESPACE_LABS must be a positive whole number" {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestHostedMaxLab(t *testing.T) {
	r, err := hostedMaxLab("")
	if err != nil || r.CPU.String() != "4" || r.Memory.String() != "8Gi" || r.CPULimit.String() != "16" || r.MemoryLimit.String() != "16Gi" ||
		r.Pods != 100 || r.Storage.String() != "50Gi" {
		t.Fatalf("defaults: %+v %v", r, err)
	}
	r, err = hostedMaxLab("memory=12Gi, pods=150,cpu=6000m")
	if err != nil || r.Memory.String() != "12Gi" || r.Pods != 150 || r.CPU.MilliValue() != 6000 || r.Storage.String() != "50Gi" {
		t.Fatalf("a subset over the defaults: %+v %v", r, err)
	}
	for _, bad := range []string{"memory", "memory=lots", "memory=0", "cpu=-1", "pods=1.5", "pods=0", "gpu=1", "cpu=1,cpu=2", "cpu=1,,memory=2Gi"} {
		if _, err := hostedMaxLab(bad); err == nil || !strings.HasPrefix(err.Error(), "CRUCIBLE_HOSTED_CLUSTER_MAX_LAB: ") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestHostedSystemReserve(t *testing.T) {
	if p, err := hostedSystemReserve(""); err != nil || p != labs.DefaultSystemReserve {
		t.Fatalf("default: %+v %v", p, err)
	}
	if p, err := hostedSystemReserve("cpu=1,memory=2Gi"); err != nil || p != (labs.ResourcePair{CPUMilli: 1000, MemoryBytes: 2 << 30}) {
		t.Fatalf("set: %+v %v", p, err)
	}
	if p, err := hostedSystemReserve("memory=512Mi"); err != nil || p != (labs.ResourcePair{CPUMilli: 500, MemoryBytes: 512 << 20}) {
		t.Fatalf("a subset: %+v %v", p, err)
	}
	for _, bad := range []string{"pods=3", "cpu=x", "memory=-1Gi"} {
		if _, err := hostedSystemReserve(bad); err == nil || !strings.HasPrefix(err.Error(), "CRUCIBLE_HOSTED_CLUSTER_SYSTEM_RESERVE: ") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
