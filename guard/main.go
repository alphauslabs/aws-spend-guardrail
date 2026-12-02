// Command guard is the guard Lambda function. One function handles the
// guard's triggers: the 5-minute schedule (pull config and reconcile), the
// daily schedule (period lifts, drift, heartbeat), and budget notifications
// (record a freeze or would-freeze). The same package runs as the stack's
// outbox function with OUTBOX_ONLY=true, writing queued events to Jennah
// apart from the guard's one-at-a-time tasks (fix-outbox-delivery D1).
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/alphauslabs/aws-spend-guardrail/internal/activity"
	"github.com/alphauslabs/aws-spend-guardrail/internal/alerttext"
	"github.com/alphauslabs/aws-spend-guardrail/internal/awsx"
	"github.com/alphauslabs/aws-spend-guardrail/internal/guard"
	"github.com/alphauslabs/aws-spend-guardrail/internal/jennah"
	"github.com/alphauslabs/aws-spend-guardrail/internal/outbox"
	"github.com/alphauslabs/aws-spend-guardrail/internal/packs/ai"
	"github.com/alphauslabs/aws-spend-guardrail/internal/prices"
	"github.com/alphauslabs/aws-spend-guardrail/schema"
	"github.com/aws/aws-lambda-go/cfn"
	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/budgets"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	lambdasvc "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/oam"
	"github.com/aws/aws-sdk-go-v2/service/organizations"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

type app struct {
	g        *guard.Guard
	consumer *outbox.Consumer
}

func env(name string) string {
	v := os.Getenv(name)
	if v == "" {
		log.Fatalf("missing environment variable %s", name)
	}
	return v
}

func envDuration(name string) time.Duration {
	d, err := time.ParseDuration(env(name))
	if err != nil {
		log.Fatalf("%s: %v", name, err)
	}
	return d
}

func secret(ctx context.Context, sm *secretsmanager.Client, arn string) string {
	out, err := sm.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: aws.String(arn)})
	if err != nil {
		log.Fatalf("read secret %s: %v", arn, err)
	}
	return strings.TrimSpace(aws.ToString(out.SecretString))
}

// budgetsRetryer retries Budgets calls adaptively, up to 10 attempts. Each run
// reads every guard budget's action, tags, and notification, and Budgets
// throttles those reads; the SDK's default 3 attempts failed a run in e2e.
func budgetsRetryer() aws.Retryer {
	return retry.NewAdaptiveMode(func(o *retry.AdaptiveModeOptions) {
		o.StandardOptions = append(o.StandardOptions, func(so *retry.StandardOptions) { so.MaxAttempts = 10 })
	})
}

// outboxOnly reports whether this function only writes queued events.
func outboxOnly() bool { return os.Getenv("OUTBOX_ONLY") == "true" }

// setupOutbox builds the outbox function: the consumer, with the writer key
// to write events and the reader key to look one up (fix-outbox-delivery D1).
func setupOutbox(ctx context.Context) *app {
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion("us-east-1"))
	if err != nil {
		log.Fatalf("aws config: %v", err)
	}
	sm := secretsmanager.NewFromConfig(cfg)
	endpoint := os.Getenv("JENNAH_ENDPOINT")
	reader, err := jennah.Dial(endpoint, secret(ctx, sm, env("READER_SECRET_ARN")))
	if err != nil {
		log.Fatalf("jennah reader: %v", err)
	}
	writer, err := jennah.Dial(endpoint, secret(ctx, sm, env("WRITER_SECRET_ARN")))
	if err != nil {
		log.Fatalf("jennah writer: %v", err)
	}
	return &app{consumer: &outbox.Consumer{Jennah: writer, Inbox: reader, DatasetID: schema.InboxDatasetID(env("MSP_ID"), env("PAYER_ACCOUNT_ID"))}}
}

func setup(ctx context.Context) *app {
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion("us-east-1"))
	if err != nil {
		log.Fatalf("aws config: %v", err)
	}
	sm := secretsmanager.NewFromConfig(cfg)
	endpoint := os.Getenv("JENNAH_ENDPOINT") // empty: the SDK's default public endpoint
	reader, err := jennah.Dial(endpoint, secret(ctx, sm, env("READER_SECRET_ARN")))
	if err != nil {
		log.Fatalf("jennah reader: %v", err)
	}
	writer, err := jennah.Dial(endpoint, secret(ctx, sm, env("WRITER_SECRET_ARN")))
	if err != nil {
		log.Fatalf("jennah writer: %v", err)
	}
	required, _ := strconv.Atoi(env("LOOSENING_REQUIRED_APPROVALS"))
	payer := env("PAYER_ACCOUNT_ID")
	mspID := env("MSP_ID")
	orgs := organizations.NewFromConfig(cfg)
	snsClient := sns.NewFromConfig(cfg)
	s := guard.Settings{
		PayerAccountID:     payer,
		MSPID:              mspID,
		GuardVersion:       version,
		StackGuardVersion:  os.Getenv("GUARD_VERSION"),
		TemplateRevision:   templateRevision(),
		PolicyA:            env("FREEZE_POLICY_A"),
		PolicyB:            env("FREEZE_POLICY_B"),
		LooseningApprovers: strings.Split(env("LOOSENING_APPROVERS"), ","),
		LooseningRequired:  required,
		LooseningWindow:    envDuration("LOOSENING_APPROVAL_WINDOW"),
		LooseningDelay:     envDuration("LOOSENING_DELAY"),
		AlertEmail:         os.Getenv("ALERT_EMAIL"), // optional
		ExportDailyCosts:   os.Getenv("EXPORT_DAILY_COSTS") == "true",
	}
	// Account names for alerts and loosening approvals
	// (add-account-names-in-alerts), cached for the life of this function
	// instance and shared by both.
	names := (&awsx.AccountNames{List: (&awsx.Org{API: orgs}).ListAccounts}).Names
	alerts := &awsx.Alerts{API: snsClient, TopicARN: env("ALERT_TOPIC_ARN"), Prefix: "[" + payer + "]", Names: names}
	a := &app{
		g: &guard.Guard{
			S:      s,
			Config: reader,
			Inbox:  reader,
			Events: &outbox.Producer{SQS: sqs.NewFromConfig(cfg), QueueURL: env("OUTBOX_QUEUE_URL")},
			Alerts: alerts,
			Names:  names,
			State:  &awsx.State{API: dynamodb.NewFromConfig(cfg), Table: env("STATE_TABLE")},
			Budgets: &awsx.Budgets{
				API:              budgets.NewFromConfig(cfg, func(o *budgets.Options) { o.Retryer = budgetsRetryer() }),
				Org:              orgs,
				AccountID:        payer,
				ExecutionRoleARN: env("BUDGETS_EXECUTION_ROLE_ARN"),
				NotifyTopicARN:   env("NOTIFY_TOPIC_ARN"),
			},
			Org:    &awsx.Org{API: orgs},
			Subs:   &awsx.AlertSubscriptions{API: snsClient, TopicARN: env("ALERT_TOPIC_ARN")},
			Keys:   []guard.GuardKey{{Name: "reader", Key: reader}, {Name: "writer", Key: writer}},
			Prices: reader,
			Spend:  &awsx.CostExplorer{API: costexplorer.NewFromConfig(cfg)},
			// The daily cost extract (add-daily-cost-extract): off unless the
			// stack's ExportDailyCosts is true.
			Costs:    &awsx.CostExplorer{API: costexplorer.NewFromConfig(cfg)},
			CostSink: &jennah.CostWriter{Client: writer, DatasetID: schema.InboxDatasetID(mspID, payer)},
		},
		consumer: &outbox.Consumer{Jennah: writer, Inbox: reader, DatasetID: schema.InboxDatasetID(mspID, payer)},
	}
	// Every alert sent from here on, the AI guard's and the startup alert's
	// included, is also recorded in the inbox (record-alerts-in-inbox).
	alerts.Record = a.g.RecordAlert
	// Shared price publishing, on in one payer org per enterprise
	// (add-scheduled-price-publish). The publisher key is read only when it's
	// used: by the publish task, and by the daily expiry check (D4, D6).
	if arn := os.Getenv("PRICE_PUBLISHER_SECRET_ARN"); arn != "" {
		dial := func(ctx context.Context) (*jennah.Client, error) {
			out, err := sm.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: aws.String(arn)})
			if err != nil {
				return nil, fmt.Errorf("read the price publisher secret: %w", err)
			}
			return jennah.Dial(endpoint, strings.TrimSpace(aws.ToString(out.SecretString)))
		}
		a.g.PublishPrices = func(ctx context.Context) (*prices.PublishResult, error) {
			j, err := dial(ctx)
			if err != nil {
				return nil, err
			}
			built, unmatched, err := prices.Fetch(ctx, prices.NewSources(cfg))
			if err != nil {
				return nil, err
			}
			release, err := ai.Prices()
			if err != nil {
				return nil, err
			}
			return prices.Publish(ctx, j, built, unmatched, prices.PublishOptions{Note: "scheduled publish by guard " + payer, Release: release})
		}
		a.g.Keys = append(a.g.Keys, guard.GuardKey{Name: "price publisher", Key: lazyKey{dial}})
	}
	if id := os.Getenv("AI_BLOCK_POLICY_ID"); id != "" && os.Getenv("AI_POLICY_ID") != "" {
		a.g.Blocks = &awsx.OrgBlockPolicy{API: orgs, PolicyID: id}
	}
	if policy := os.Getenv("AI_POLICY_ID"); policy != "" {
		fast, err := fastPath(ctx, cfg, orgs, policy)
		if err != nil {
			// The budget guard keeps working; the AI guard reports why it
			// can't start.
			a.g.Alerts.Alert(ctx, "guardrail: AI guard not started", aiNotStarted(err))
		} else {
			a.g.Fast = fast
		}
	}
	hash, err := awsx.CodeSHA256(ctx, lambdasvc.NewFromConfig(cfg), os.Getenv("AWS_LAMBDA_FUNCTION_NAME"))
	a.g.SetCodeHash(ctx, hash, err)
	a.g.CheckDeployment(ctx)
	return a
}

type probe struct {
	Task        string `json:"task"`
	RequestType string `json:"RequestType"` // CloudFormation custom resource
	Source      string `json:"source"`      // EventBridge
	Records     []struct {
		EventSource  string `json:"eventSource"`
		EventSource2 string `json:"EventSource"`
	} `json:"Records"`
}

// Kinds of invocation the function handles.
const (
	routeTeardown = "teardown"
	routePull     = "pull"
	routeDaily    = "daily"
	routeOutbox   = "outbox"
	routeNotify   = "notification"
	routeCoverage = "coverage"
	routeTrail    = "trail"
	routePrices   = "publish_prices"
)

// route names what an incoming event is, without acting on it.
func route(raw json.RawMessage) (string, error) {
	var p probe
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", fmt.Errorf("unrecognized event: %w", err)
	}
	switch {
	case p.RequestType != "":
		return routeTeardown, nil
	case p.Task == "pull":
		return routePull, nil
	case p.Task == "daily":
		return routeDaily, nil
	case p.Task == "trail":
		return routeTrail, nil
	case p.Task == "publish_prices":
		return routePrices, nil
	case p.Source == "aws.organizations":
		return routeCoverage, nil // an account created, invited or moved
	case len(p.Records) > 0 && p.Records[0].EventSource == "aws:sqs":
		return routeOutbox, nil
	case len(p.Records) > 0 && p.Records[0].EventSource2 == "aws:sns":
		return routeNotify, nil
	}
	return "", fmt.Errorf("unrecognized event: %.200s", raw)
}

func (a *app) handle(ctx context.Context, raw json.RawMessage) (any, error) {
	r, err := route(raw)
	if err != nil {
		return nil, err
	}
	if a.g == nil && r != routeOutbox {
		return nil, fmt.Errorf("the outbox function only writes queued events, not %s", r)
	}
	switch r {
	case routeTeardown:
		var ev cfn.Event
		if err := json.Unmarshal(raw, &ev); err != nil {
			return nil, err
		}
		cfn.LambdaWrap(func(ctx context.Context, ev cfn.Event) (string, map[string]any, error) {
			if ev.RequestType == cfn.RequestDelete {
				return "guardrail-teardown", nil, a.g.Teardown(ctx)
			}
			return "guardrail-teardown", nil, nil
		})(ctx, ev)
		return nil, nil
	case routePull:
		return nil, a.g.Pull(ctx)
	case routeDaily:
		return nil, a.g.Daily(ctx)
	case routePrices:
		return nil, a.g.PublishSharedPrices(ctx)
	case routeTrail:
		return nil, a.g.Trail(ctx)
	case routeCoverage:
		return nil, a.g.CheckCoverage(ctx)
	case routeOutbox:
		var ev events.SQSEvent
		if err := json.Unmarshal(raw, &ev); err != nil {
			return nil, err
		}
		return a.consumer.Handle(ctx, ev)
	case routeNotify:
		var ev events.SNSEvent
		if err := json.Unmarshal(raw, &ev); err != nil {
			return nil, err
		}
		for _, r := range ev.Records {
			name, err := awsx.BudgetNameFromNotification(r.SNS.Message)
			if err != nil {
				log.Printf("ignoring notification without a budget name: %v", err)
				continue
			}
			if err := a.g.OnThreshold(ctx, name); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}
	return nil, fmt.Errorf("unhandled route %q", r)
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "-version" {
		fmt.Println(version)
		return
	}
	var a *app
	if outboxOnly() {
		a = setupOutbox(context.Background())
	} else {
		a = setup(context.Background())
	}
	lambda.Start(a.handle)
}

// fastPath builds the AI guard from the stack's environment: the trail bucket
// (in its own region), the organization id in the trail's key layout, the
// state table, and the AI cutoff policy.
func fastPath(ctx context.Context, cfg aws.Config, orgs *organizations.Client, policyID string) (*guard.FastPath, error) {
	bucket := env("TRAIL_BUCKET")
	s3c := s3.NewFromConfig(cfg)
	loc, err := s3c.GetBucketLocation(ctx, &s3.GetBucketLocationInput{Bucket: aws.String(bucket)})
	if err != nil {
		return nil, fmt.Errorf("find the region of trail bucket %s: %w", bucket, err)
	}
	region := string(loc.LocationConstraint)
	if region == "" {
		region = "us-east-1"
	}
	s3c = s3.NewFromConfig(cfg, func(o *s3.Options) { o.Region = region })
	org, err := orgs.DescribeOrganization(ctx, &organizations.DescribeOrganizationInput{})
	if err != nil {
		return nil, fmt.Errorf("read the organization id: %w", err)
	}
	base := "AWSLogs/" + aws.ToString(org.Organization.Id) + "/"
	if p := os.Getenv("TRAIL_PREFIX"); p != "" {
		base = p + "/" + base
	}
	prices, err := ai.Prices()
	if err != nil {
		return nil, err
	}
	store := &awsx.ActivityStore{API: dynamodb.NewFromConfig(cfg), Table: env("STATE_TABLE")}
	// Mantle usage and prompt-cache tokens, read from metrics shared with
	// this account, per listed region (add-mantle-usage D2, D5;
	// count-prompt-cache D2, D3).
	metricRegions := splitRegions(os.Getenv("METRIC_REGIONS"))
	var metrics []*activity.MetricsReader
	for _, r := range metricRegions {
		cw := cloudwatch.NewFromConfig(cfg, func(o *cloudwatch.Options) { o.Region = r })
		sinks := oam.NewFromConfig(cfg, func(o *oam.Options) { o.Region = r })
		metrics = append(metrics,
			&activity.MetricsReader{Region: r, Source: &awsx.MantleMetrics{API: cw, Sinks: sinks}, Store: store},
			&activity.MetricsReader{Region: r, Source: &awsx.CacheMetrics{API: cw, Sinks: sinks}, Store: store, Kind: activity.MetricsCache, Every: activity.CacheEvery})
	}
	return &guard.FastPath{
		Engine: &activity.Engine{
			Reader:   &activity.Reader{Bucket: &awsx.TrailBucket{API: s3c, Name: bucket}, Store: store, Base: base},
			Metrics:  metrics,
			Store:    store,
			Policies: &awsx.PackPolicies{API: orgs},
		},
		Prices:        prices,
		AIPolicyID:    policyID,
		MetricRegions: metricRegions,
		MantleLinks: func(ctx context.Context, region string) (string, map[string]bool, error) {
			return awsx.MantleLinks(ctx, oam.NewFromConfig(cfg, func(o *oam.Options) { o.Region = region }))
		},
		BedrockCost:    (&awsx.CostExplorer{API: costexplorer.NewFromConfig(cfg)}).BedrockMonth,
		BedrockRegions: (&awsx.CostExplorer{API: costexplorer.NewFromConfig(cfg)}).BedrockRegions,
		Ultrafast: func(ctx context.Context, region string, from time.Time) ([]activity.UltrafastTokens, error) {
			return awsx.Ultrafast(ctx, cloudwatch.NewFromConfig(cfg, func(o *cloudwatch.Options) { o.Region = region }), from)
		},
	}, nil
}

// aiNotStarted is the alert body when the AI guard can't start; the budget
// guard keeps working.
func aiNotStarted(err error) string {
	return alerttext.WithError("The AI guard could not start, so AI spend is not being watched. The budget guard keeps working. It tries again the next time the function starts.", err)
}

// templateRevision is the stack template's TEMPLATE_REVISION, or 0 when the
// template predates it (add-guard-upgrades D2).
func templateRevision() int {
	n, err := strconv.Atoi(os.Getenv("TEMPLATE_REVISION"))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// lazyKey dials a key only when its expiry is checked, so a task that doesn't
// use it never holds it.
type lazyKey struct {
	dial func(ctx context.Context) (*jennah.Client, error)
}

func (k lazyKey) CallingKey(ctx context.Context) (jennah.KeyInfo, error) {
	j, err := k.dial(ctx)
	if err != nil {
		return jennah.KeyInfo{}, err
	}
	return j.CallingKey(ctx)
}

// splitRegions reads a comma-separated region list, ignoring blanks.
func splitRegions(s string) []string {
	var out []string
	for _, r := range strings.Split(s, ",") {
		if r = strings.TrimSpace(r); r != "" {
			out = append(out, r)
		}
	}
	return out
}
