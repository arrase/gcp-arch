package extract

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"cloud.google.com/go/asset/apiv1/assetpb"
	"cloud.google.com/go/auth"
	"cloud.google.com/go/auth/credentials"
	"cloud.google.com/go/monitoring/apiv3/v2/monitoringpb"
	"golang.org/x/time/rate"
	"google.golang.org/api/bigquery/v2"
	"google.golang.org/api/dataflow/v1b3"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
	gtransport "google.golang.org/api/transport/grpc"
	htransport "google.golang.org/api/transport/http"
	"google.golang.org/genai"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	// DefaultCAIRPM caps Cloud Asset Inventory ListAssets below GCP's 100 RPM ceiling.
	DefaultCAIRPM = 80
	// DefaultMonitoringQPS caps Cloud Monitoring ListTimeSeries requests per second.
	DefaultMonitoringQPS = 10
	// DefaultEnricherQPS caps per-enricher BigQuery and Dataflow requests per second.
	DefaultEnricherQPS = 10

	// DefaultVertexLocation is the default Vertex AI endpoint location for Gemini 4.
	DefaultVertexLocation = "global"
	// DefaultVertexModel is the default Vertex AI model identifier.
	DefaultVertexModel = "gemini-4-carbon"

	maxRateLimitRetries = 5
	defaultRetryBackoff = time.Second
	maxRetryBackoff     = 16 * time.Second
	defaultHTTPTimeout  = 60 * time.Second
	maxGRPCRecvMsgBytes = 32 << 20
	maxDrainBodyBytes   = 64 << 10

	cloudPlatformReadOnlyScope = "https://www.googleapis.com/auth/cloud-platform.read-only"
	cloudPlatformScope         = "https://www.googleapis.com/auth/cloud-platform"
	defaultAssetEndpoint       = "cloudasset.googleapis.com:443"
	defaultMonitoringEndpoint  = "monitoring.googleapis.com:443"
	defaultGlobalVertexBase    = "https://aiplatform.googleapis.com"
	errorInfoTypeSuffix        = "google.rpc.ErrorInfo"
)

var optionalEnricherServices = map[string]bool{
	svcBigQuery:                 true,
	"dataflow.googleapis.com":   true,
	"monitoring.googleapis.com": true,
}

// ErrorKind categorizes GCP API errors into fatal quota/auth failures vs target-scope degradations.
type ErrorKind string

// Supported ErrorKind classifications.
const (
	ErrorKindNone                  ErrorKind = ""
	ErrorKindQuotaFatal            ErrorKind = "QUOTA_FATAL"
	ErrorKindIAMDenied             ErrorKind = "IAM_DENIED"
	ErrorKindVPCSCBlocked          ErrorKind = "VPC_SC_BLOCKED"
	ErrorKindTargetServiceDisabled ErrorKind = "TARGET_SERVICE_DISABLED"
	ErrorKindUnauthenticated       ErrorKind = "UNAUTHENTICATED"
	ErrorKindOther                 ErrorKind = "OTHER"
)

// ClassifiedError captures structured Google RPC ErrorInfo unpacked from gRPC or REST errors.
type ClassifiedError struct {
	Kind      ErrorKind
	Reason    string
	Domain    string
	VPCSCUUID string
	Message   string
	Metadata  map[string]string
	Err       error
}

// IsFatalQuota reports whether the error indicates a fatal caller quota-project failure.
func (c ClassifiedError) IsFatalQuota() bool {
	return c.Kind == ErrorKindQuotaFatal
}

// IsDegraded reports whether the error indicates a non-fatal target-scope permission,
// VPC-SC block, or disabled target child-project API.
func (c ClassifiedError) IsDegraded() bool {
	return c.Kind == ErrorKindIAMDenied ||
		c.Kind == ErrorKindVPCSCBlocked ||
		c.Kind == ErrorKindTargetServiceDisabled
}

// CoverageState maps a degraded error kind into the corresponding CoverageState.
func (c ClassifiedError) CoverageState() CoverageState {
	switch c.Kind {
	case ErrorKindVPCSCBlocked:
		return CoverageVPCSCBlocked
	case ErrorKindIAMDenied:
		return CoverageIAMDenied
	case ErrorKindTargetServiceDisabled:
		return CoverageServiceDisabled
	default:
		return ""
	}
}

// QuotaProjectError is returned immediately when the caller's quota project cannot serve API requests.
type QuotaProjectError struct {
	Classified ClassifiedError
}

func (e *QuotaProjectError) Error() string {
	return fmt.Sprintf("quota project error (%s): %s", e.Classified.Reason, e.Classified.Message)
}

func (e *QuotaProjectError) Unwrap() error { return e.Classified.Err }

// ClassifyGCPError inspects REST *googleapi.Error, google.golang.org/genai APIError, and gRPC
// status details (*errdetails.ErrorInfo) to distinguish fatal caller quota-project failures
// from target-scope degradations.
func ClassifyGCPError(err error, callerQuotaProject, targetProjectID, targetProjectNumber string) ClassifiedError {
	if err == nil {
		return ClassifiedError{Kind: ErrorKindNone}
	}

	out := ClassifiedError{
		Kind:    ErrorKindOther,
		Message: err.Error(),
		Err:     err,
	}

	var gerr *googleapi.Error
	if errors.As(err, &gerr) {
		if gerr.Message != "" {
			out.Message = gerr.Message
		}
		extractRESTErrorInfo(gerr, &out)
		classifyFromReasonAndCode(&out, codes.OK, gerr.Code, callerQuotaProject, targetProjectID, targetProjectNumber)
		return out
	}

	if apiErr, ok := extractGenAIError(err); ok {
		if apiErr.Message != "" {
			out.Message = apiErr.Message
		}
		extractErrorInfoFromMapDetails(apiErr.Details, &out)
		classifyFromReasonAndCode(&out, codes.OK, apiErr.Code, callerQuotaProject, targetProjectID, targetProjectNumber)
		return out
	}

	if st, ok := status.FromError(err); ok && st.Code() != codes.OK {
		out.Message = st.Message()
		for _, detail := range st.Details() {
			if ei, ok := detail.(*errdetails.ErrorInfo); ok {
				out.Reason = ei.GetReason()
				out.Domain = ei.GetDomain()
				out.Metadata = ei.GetMetadata()
				break
			}
		}
		classifyFromReasonAndCode(&out, st.Code(), 0, callerQuotaProject, targetProjectID, targetProjectNumber)
		return out
	}

	return out
}

func extractGenAIError(err error) (genai.APIError, bool) {
	var apiErr genai.APIError
	if errors.As(err, &apiErr) {
		return apiErr, true
	}
	var apiErrPtr *genai.APIError
	if errors.As(err, &apiErrPtr) && apiErrPtr != nil {
		return *apiErrPtr, true
	}
	return genai.APIError{}, false
}

func extractRESTErrorInfo(gerr *googleapi.Error, out *ClassifiedError) {
	if extractErrorInfoFromDetails(gerr.Details, out) {
		return
	}
	if extractErrorInfoFromBody(gerr.Body, out) {
		return
	}
	if out.Reason == "" && len(gerr.Errors) > 0 {
		out.Reason = gerr.Errors[0].Reason
	}
}

func extractErrorInfoFromDetails(details []any, out *ClassifiedError) bool {
	for _, raw := range details {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		typeURL, _ := m["@type"].(string)
		if !strings.HasSuffix(typeURL, errorInfoTypeSuffix) {
			continue
		}
		applyErrorInfoMap(m, out)
		return true
	}
	return false
}

func extractErrorInfoFromMapDetails(details []map[string]any, out *ClassifiedError) bool {
	for _, m := range details {
		typeURL, _ := m["@type"].(string)
		if !strings.HasSuffix(typeURL, errorInfoTypeSuffix) {
			continue
		}
		applyErrorInfoMap(m, out)
		return true
	}
	return false
}

func applyErrorInfoMap(m map[string]any, out *ClassifiedError) {
	if r, ok := m["reason"].(string); ok {
		out.Reason = r
	}
	if d, ok := m["domain"].(string); ok {
		out.Domain = d
	}
	if meta, ok := m["metadata"].(map[string]any); ok {
		out.Metadata = extractStringAnyMap(meta)
	}
}

func extractStringAnyMap(meta map[string]any) map[string]string {
	out := make(map[string]string, len(meta))
	for k, v := range meta {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

func extractErrorInfoFromBody(body string, out *ClassifiedError) bool {
	if body == "" {
		return false
	}
	var payload struct {
		Error struct {
			Details []struct {
				Type     string         `json:"@type"`
				Reason   string         `json:"reason"`
				Domain   string         `json:"domain"`
				Metadata map[string]any `json:"metadata"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(body), &payload) != nil {
		return false
	}
	for _, d := range payload.Error.Details {
		if !strings.HasSuffix(d.Type, errorInfoTypeSuffix) {
			continue
		}
		out.Reason = d.Reason
		out.Domain = d.Domain
		if len(d.Metadata) > 0 {
			out.Metadata = extractStringAnyMap(d.Metadata)
		}
		return true
	}
	return false
}

func trimProjectPrefix(s string) string {
	return strings.TrimPrefix(strings.TrimSpace(s), prefixProjects)
}

func matchesTargetProject(candidate, targetID, targetNum string) bool {
	if candidate == "" {
		return false
	}
	return (targetID != "" && candidate == targetID) || (targetNum != "" && candidate == targetNum)
}

func classifyDisabledServiceKind(reason, domain string, meta map[string]string, callerQuotaProject, targetProjectID, targetProjectNumber string) ErrorKind {
	c := trimProjectPrefix(meta["consumer"])
	callerQP := trimProjectPrefix(callerQuotaProject)
	targetID := trimProjectPrefix(targetProjectID)
	targetNum := trimProjectPrefix(targetProjectNumber)

	if targetID == "" && targetNum == "" {
		return ErrorKindQuotaFatal
	}
	if !matchesTargetProject(c, targetID, targetNum) {
		return ErrorKindQuotaFatal
	}
	if matchesTargetProject(callerQP, targetID, targetNum) || (callerQP != "" && c == callerQP) {
		svc := strings.ToLower(strings.TrimSpace(meta["service"]))
		if svc == "" {
			svc = strings.ToLower(strings.TrimSpace(domain))
		}
		if reason == "SERVICE_DISABLED" && optionalEnricherServices[svc] {
			return ErrorKindTargetServiceDisabled
		}
		return ErrorKindQuotaFatal
	}
	return ErrorKindTargetServiceDisabled
}

func classifyFromReasonAndCode(
	out *ClassifiedError,
	grpcCode codes.Code,
	httpCode int,
	callerQuotaProject, targetProjectID, targetProjectNumber string,
) {
	if uuid := out.Metadata["vpcServiceControlsUniqueIdentifier"]; uuid != "" {
		out.VPCSCUUID = uuid
	}

	switch out.Reason {
	case "USER_PROJECT_DENIED":
		out.Kind = ErrorKindQuotaFatal
		return
	case "SERVICE_DISABLED", "BILLING_DISABLED":
		out.Kind = classifyDisabledServiceKind(out.Reason, out.Domain, out.Metadata, callerQuotaProject, targetProjectID, targetProjectNumber)
		return
	case "SECURITY_POLICY_VIOLATED", "VPC_SERVICE_CONTROLS":
		out.Kind = ErrorKindVPCSCBlocked
		return
	case "IAM_PERMISSION_DENIED":
		out.Kind = ErrorKindIAMDenied
		return
	}

	switch {
	case out.VPCSCUUID != "":
		out.Kind = ErrorKindVPCSCBlocked
	case grpcCode == codes.Unauthenticated || httpCode == http.StatusUnauthorized:
		out.Kind = ErrorKindUnauthenticated
	case grpcCode == codes.PermissionDenied || httpCode == http.StatusForbidden:
		out.Kind = ErrorKindIAMDenied
	}
}

func isRateLimitReason(reason string) bool {
	return reason == "RATE_LIMIT_EXCEEDED" ||
		reason == "rateLimitExceeded" ||
		reason == "userRateLimitExceeded"
}

func isRateLimitError(err error) bool {
	if err == nil {
		return false
	}
	if isGRPCRateLimitError(err) || isRESTRateLimitError(err) {
		return true
	}
	apiErr, ok := extractGenAIError(err)
	return ok && apiErr.Code == http.StatusTooManyRequests
}

func isGRPCRateLimitError(err error) bool {
	st, ok := status.FromError(err)
	if !ok {
		return false
	}
	if st.Code() == codes.ResourceExhausted {
		return true
	}
	for _, detail := range st.Details() {
		if ei, ok := detail.(*errdetails.ErrorInfo); ok && isRateLimitReason(ei.GetReason()) {
			return true
		}
	}
	return false
}

func isRESTRateLimitError(err error) bool {
	var gerr *googleapi.Error
	if !errors.As(err, &gerr) {
		return false
	}
	if gerr.Code == http.StatusTooManyRequests {
		return true
	}
	var ce ClassifiedError
	extractRESTErrorInfo(gerr, &ce)
	if isRateLimitReason(ce.Reason) {
		return true
	}
	for _, item := range gerr.Errors {
		if isRateLimitReason(item.Reason) {
			return true
		}
	}
	return false
}

func jitterBackoff(d time.Duration) time.Duration {
	quarter := d / 4
	if quarter <= 0 {
		return d
	}
	// Bounded ±25% jitter in [0.75*d, 1.25*d].
	return d - quarter + time.Duration(rand.Int64N(int64(2*quarter)+1))
}

func retryOnRateLimit(ctx context.Context, baseBackoff time.Duration, fn func() error) error {
	if baseBackoff <= 0 {
		baseBackoff = defaultRetryBackoff
	}
	backoff := baseBackoff
	for attempt := 0; ; attempt++ {
		err := fn()
		if err == nil || attempt >= maxRateLimitRetries || !isRateLimitError(err) {
			return err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		timer := time.NewTimer(jitterBackoff(backoff))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		backoff = min(backoff*2, maxRetryBackoff)
	}
}

func doRateLimited[T any](ctx context.Context, lim *rate.Limiter, backoff time.Duration, fn func() (T, error)) (T, error) {
	var res T
	err := retryOnRateLimit(ctx, backoff, func() error {
		if err := waitLimiter(ctx, lim); err != nil {
			return err
		}
		var callErr error
		res, callErr = fn()
		return callErr
	})
	return res, err
}

func waitLimiter(ctx context.Context, lim *rate.Limiter) error {
	if lim == nil {
		return nil
	}
	return lim.Wait(ctx)
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

// ClientOptions configures read-only GCP API clients, quota project handling, rate limiters,
// and optional test connection overrides.
type ClientOptions struct {
	QuotaProject        string
	ProjectAliases      map[string]string
	AssetConn           *grpc.ClientConn
	MonitoringConn      *grpc.ClientConn
	HTTPClient          *http.Client
	BigQueryEndpoint    string
	DataflowEndpoint    string
	CAIRateLimit        rate.Limit
	MonitoringRateLimit rate.Limit
	BQLimiter           *rate.Limiter
	DataflowLimiter     *rate.Limiter
	ProgressWriter      io.Writer
	RetryBackoff        time.Duration
}

// Clients bundles read-only GCP API clients, shared rate limiters, and progress reporting.
type Clients struct {
	QuotaProject      string
	ProjectAliases    map[string]string
	Asset             assetpb.AssetServiceClient
	Monitoring        monitoringpb.MetricServiceClient
	BigQuery          *bigquery.Service
	Dataflow          *dataflow.Service
	CAILimiter        *rate.Limiter
	MonitoringLimiter *rate.Limiter
	BQLimiter         *rate.Limiter
	DataflowLimiter   *rate.Limiter
	ProgressWriter    io.Writer

	retryBackoff time.Duration
	progressMu   sync.Mutex
	lastProgress time.Time
	closers      []io.Closer
}

// ReportProgress writes a formatted progress line to ProgressWriter, throttled to at most once
// per second unless force is true. Safe for concurrent calls.
func (c *Clients) ReportProgress(force bool, format string, args ...any) {
	if c == nil || c.ProgressWriter == nil {
		return
	}
	c.progressMu.Lock()
	defer c.progressMu.Unlock()
	now := time.Now()
	if !force && !c.lastProgress.IsZero() && now.Sub(c.lastProgress) < time.Second {
		return
	}
	c.lastProgress = now
	if !strings.HasSuffix(format, "\n") {
		format += "\n"
	}
	_, _ = fmt.Fprintf(c.ProgressWriter, format, args...)
}

// Close releases all gRPC connections and idle HTTP connections opened by NewClients.
func (c *Clients) Close() error {
	if c == nil {
		return nil
	}
	var firstErr error
	for _, cl := range c.closers {
		if err := cl.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ResolveQuotaProject returns explicitQuotaProject if non-empty, otherwise preserves the
// quota_project_id embedded in ADC JSON. It never falls back to a target workload project.
func ResolveQuotaProject(creds *auth.Credentials, explicitQuotaProject string) string {
	return ResolveQuotaProjectContext(context.Background(), creds, explicitQuotaProject)
}

// ResolveQuotaProjectContext returns explicitQuotaProject if non-empty, otherwise preserves the
// quota_project_id embedded in ADC JSON while honoring ctx. It never falls back to a target
// workload project.
func ResolveQuotaProjectContext(ctx context.Context, creds *auth.Credentials, explicitQuotaProject string) string {
	if qp := strings.TrimSpace(explicitQuotaProject); qp != "" {
		return qp
	}
	if creds == nil {
		return ""
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if qp, err := creds.QuotaProjectID(ctx); err == nil {
		return strings.TrimSpace(qp)
	}
	return ""
}

// NewClients initializes strictly read-only GCP clients (cloud-platform.read-only) with
// shared CAI (<= 80 RPM) and Monitoring/BigQuery/Dataflow (<= 10 QPS) rate limiters.
func NewClients(ctx context.Context, opts ClientOptions) (*Clients, error) {
	c := newClientsWithLimiters(opts)

	baseOpts, qp, err := resolveReadOnlyBaseOptions(ctx, opts)
	if err != nil {
		return nil, err
	}
	c.QuotaProject = qp

	assetConn, err := dialOrReuse(ctx, opts.AssetConn, defaultAssetEndpoint, baseOpts, &c.closers)
	if err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("dial Cloud Asset Inventory: %w", err)
	}
	c.Asset = assetpb.NewAssetServiceClient(assetConn)

	monConn, err := dialOrReuse(ctx, opts.MonitoringConn, defaultMonitoringEndpoint, baseOpts, &c.closers)
	if err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("dial Cloud Monitoring: %w", err)
	}
	c.Monitoring = monitoringpb.NewMetricServiceClient(monConn)

	if err := initRESTServices(ctx, c, opts, baseOpts); err != nil {
		_ = c.Close()
		return nil, err
	}

	return c, nil
}

func newClientsWithLimiters(opts ClientOptions) *Clients {
	caiRate := opts.CAIRateLimit
	if caiRate <= 0 {
		caiRate = rate.Every(time.Minute / DefaultCAIRPM)
	}
	monRate := opts.MonitoringRateLimit
	if monRate <= 0 {
		monRate = rate.Limit(DefaultMonitoringQPS)
	}
	bqLimiter := opts.BQLimiter
	if bqLimiter == nil {
		bqLimiter = rate.NewLimiter(rate.Limit(DefaultEnricherQPS), DefaultEnricherQPS)
	}
	dfLimiter := opts.DataflowLimiter
	if dfLimiter == nil {
		dfLimiter = rate.NewLimiter(rate.Limit(DefaultEnricherQPS), DefaultEnricherQPS)
	}

	return &Clients{
		ProjectAliases:    opts.ProjectAliases,
		CAILimiter:        rate.NewLimiter(caiRate, 1),
		MonitoringLimiter: rate.NewLimiter(monRate, 1),
		BQLimiter:         bqLimiter,
		DataflowLimiter:   dfLimiter,
		ProgressWriter:    opts.ProgressWriter,
		retryBackoff:      opts.RetryBackoff,
	}
}

func resolveReadOnlyBaseOptions(ctx context.Context, opts ClientOptions) ([]option.ClientOption, string, error) {
	if opts.AssetConn != nil && opts.MonitoringConn != nil && opts.HTTPClient != nil {
		return nil, strings.TrimSpace(opts.QuotaProject), nil
	}
	creds, err := credentials.DetectDefault(&credentials.DetectOptions{
		Scopes: []string{cloudPlatformReadOnlyScope},
	})
	if err != nil {
		return nil, "", fmt.Errorf("load Application Default Credentials: %w", err)
	}
	qp := ResolveQuotaProjectContext(ctx, creds, opts.QuotaProject)
	baseOpts := []option.ClientOption{
		option.WithAuthCredentials(creds),
		option.WithTelemetryDisabled(),
	}
	if qp != "" {
		baseOpts = append(baseOpts, option.WithQuotaProject(qp))
	}
	return baseOpts, qp, nil
}

func initRESTServices(ctx context.Context, c *Clients, opts ClientOptions, baseOpts []option.ClientOption) error {
	hc := opts.HTTPClient
	if hc == nil {
		var err error
		hc, _, err = htransport.NewClient(ctx, baseOpts...)
		if err != nil {
			return fmt.Errorf("create oauth2 HTTP client: %w", err)
		}
		hc.Timeout = defaultHTTPTimeout
		c.closers = append(c.closers, closerFunc(func() error {
			hc.CloseIdleConnections()
			return nil
		}))
	}

	bqSvc, err := bigquery.NewService(ctx, restClientOptions(hc, opts.BigQueryEndpoint)...)
	if err != nil {
		return fmt.Errorf("init BigQuery client: %w", err)
	}
	c.BigQuery = bqSvc

	dfSvc, err := dataflow.NewService(ctx, restClientOptions(hc, opts.DataflowEndpoint)...)
	if err != nil {
		return fmt.Errorf("init Dataflow client: %w", err)
	}
	c.Dataflow = dfSvc

	return nil
}

func restClientOptions(hc *http.Client, endpoint string) []option.ClientOption {
	opts := []option.ClientOption{option.WithHTTPClient(hc)}
	if ep := strings.TrimSpace(endpoint); ep != "" {
		opts = append(opts, option.WithEndpoint(ep))
	}
	return opts
}

func dialOrReuse(
	ctx context.Context,
	existing *grpc.ClientConn,
	endpoint string,
	baseOpts []option.ClientOption,
	closers *[]io.Closer,
) (*grpc.ClientConn, error) {
	if existing != nil {
		return existing, nil
	}
	dialOpts := slices.Concat(baseOpts, []option.ClientOption{
		option.WithEndpoint(endpoint),
		option.WithGRPCDialOption(grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxGRPCRecvMsgBytes))),
	})
	conn, err := gtransport.Dial(ctx, dialOpts...)
	if err != nil {
		return nil, err
	}
	*closers = append(*closers, conn)
	return conn, nil
}
