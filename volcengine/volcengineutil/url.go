package volcengineutil

import (
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"strings"

	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/endpoints"
)

// Copy from https://github.com/aws/aws-sdk-go
// May have been modified by Beijing Volcanoengine Technology Ltd.

type Endpoint struct {
	//UseSSL bool
	//Locate bool
	//UseInternal                 bool
	CustomerEndpoint string
	//CustomerDomainIgnoreService bool

}

func NewEndpoint() *Endpoint {
	return &Endpoint{}
}

func (c *Endpoint) WithCustomerEndpoint(customerEndpoint string) *Endpoint {
	c.CustomerEndpoint = customerEndpoint
	return c
}

type ServiceInfo struct {
	Service string
	Region  string
}

func (c *Endpoint) GetEndpoint() string {
	if c.CustomerEndpoint != "" {
		return c.CustomerEndpoint
	} else {
		return endpoint
	}
}

const (
	separator               = "."
	openPrefix              = "open"
	endpointSuffix          = separator + "volcengineapi.com"
	dualstackEndpointSuffix = separator + "volcengine-api.com"
)

var endpoint = openPrefix + endpointSuffix

type RegionEndpointMap map[string]string

type ServiceEndpointInfo struct {
	Service        string
	IsGlobal       bool
	GlobalEndpoint string
	RegionEndpointMap
}

const (
	regionCodeCNBeijingAutoDriving  = "cn-beijing-autodriving"
	regionCodeAPSouthEast2          = "ap-southeast-2"
	regionCodeAPSouthEast3          = "ap-southeast-3"
	regionCodeCNShanghaiAutoDriving = "cn-shanghai-autodriving"
	regionCodeCNBeijingSelfdrive    = "cn-beijing-selfdrive"
)

var defaultEndpoint = map[string]*ServiceEndpointInfo{
	"vpc":                         {Service: "vpc", IsGlobal: false},
	"ecs":                         {Service: "ecs", IsGlobal: false},
	"billing":                     {Service: "billing", IsGlobal: true},
	"ark":                         {Service: "ark", IsGlobal: false},
	"iam":                         {Service: "iam", IsGlobal: true},
	"mcs":                         {Service: "mcs", IsGlobal: false},
	"rocketmq":                    {Service: "rocketmq", IsGlobal: false},
	"bytehouse":                   {Service: "bytehouse", IsGlobal: false},
	"dns":                         {Service: "dns", IsGlobal: true},
	"autoscaling":                 {Service: "autoscaling", IsGlobal: false},
	"spark":                       {Service: "spark", IsGlobal: false},
	"cloud_detect":                {Service: "cloud_detect", IsGlobal: false},
	"filenas":                     {Service: "filenas", IsGlobal: false},
	"escloud":                     {Service: "escloud", IsGlobal: false},
	"flink":                       {Service: "flink", IsGlobal: false},
	"cp":                          {Service: "cp", IsGlobal: false},
	"vefaas":                      {Service: "vefaas", IsGlobal: false},
	"ml_platform":                 {Service: "ml_platform", IsGlobal: false},
	"edx":                         {Service: "edx", IsGlobal: true},
	"dcdn":                        {Service: "dcdn", IsGlobal: true},
	"cdn":                         {Service: "cdn", IsGlobal: true},
	"kafka":                       {Service: "kafka", IsGlobal: false},
	"certificate_service":         {Service: "certificate_service", IsGlobal: true},
	"waf":                         {Service: "waf", IsGlobal: true},
	"rds_mssql":                   {Service: "rds_mssql", IsGlobal: false},
	"cloudtrail":                  {Service: "cloudtrail", IsGlobal: false},
	"vei_api":                     {Service: "vei_api", IsGlobal: true},
	"cen":                         {Service: "cen", IsGlobal: true},
	"rabbitmq":                    {Service: "rabbitmq", IsGlobal: false},
	"vmp":                         {Service: "vmp", IsGlobal: false},
	"volc_observe":                {Service: "volc_observe", IsGlobal: false},
	"dataleap":                    {Service: "dataleap", IsGlobal: false},
	"fw_center":                   {Service: "fw_center", IsGlobal: true},
	"redis":                       {Service: "redis", IsGlobal: false},
	"mcdn":                        {Service: "mcdn", IsGlobal: true},
	"cloudidentity":               {Service: "cloudidentity", IsGlobal: false},
	"vedbm":                       {Service: "vedbm", IsGlobal: false},
	"cv":                          {Service: "cv", IsGlobal: true},
	"translate":                   {Service: "translate", IsGlobal: true},
	"cloud_trail":                 {Service: "cloud_trail", IsGlobal: false},
	"bio":                         {Service: "bio", IsGlobal: false},
	"nta":                         {Service: "nta", IsGlobal: true},
	"elasticmapreduce":            {Service: "elasticmapreduce", IsGlobal: false},
	"vepfs":                       {Service: "vepfs", IsGlobal: false},
	"seccenter":                   {Service: "seccenter", IsGlobal: true},
	"advdefence":                  {Service: "advdefence", IsGlobal: true},
	"tis":                         {Service: "tis", IsGlobal: false},
	"organization":                {Service: "organization", IsGlobal: true},
	"vke":                         {Service: "vke", IsGlobal: false},
	"Redis":                       {Service: "Redis", IsGlobal: false},
	"privatelink":                 {Service: "privatelink", IsGlobal: false},
	"RocketMQ":                    {Service: "RocketMQ", IsGlobal: false},
	"Kafka":                       {Service: "Kafka", IsGlobal: false},
	"rds_mysql":                   {Service: "rds_mysql", IsGlobal: false},
	"rds_postgresql":              {Service: "rds_postgresql", IsGlobal: false},
	"storage_ebs":                 {Service: "storage_ebs", IsGlobal: false},
	"clb":                         {Service: "clb", IsGlobal: false},
	"alb":                         {Service: "alb", IsGlobal: false},
	"FileNAS":                     {Service: "FileNAS", IsGlobal: false},
	"configcenter":                {Service: "configcenter", IsGlobal: false},
	"cr":                          {Service: "cr", IsGlobal: false},
	"sts":                         {Service: "sts", IsGlobal: false},
	"mongodb":                     {Service: "mongodb", IsGlobal: false},
	"transitrouter":               {Service: "transitrouter", IsGlobal: false},
	"Volc_Observe":                {Service: "Volc_Observe", IsGlobal: false},
	"dms":                         {Service: "dms", IsGlobal: false},
	"auto_scaling":                {Service: "auto_scaling", IsGlobal: false},
	"directconnect":               {Service: "directconnect", IsGlobal: false},
	"kms":                         {Service: "kms", IsGlobal: false},
	"dbw":                         {Service: "dbw", IsGlobal: false},
	"dts":                         {Service: "dts", IsGlobal: false},
	"natgateway":                  {Service: "natgateway", IsGlobal: false},
	"tos":                         {Service: "tos", IsGlobal: false},
	"TLS":                         {Service: "TLS", IsGlobal: false},
	"vpn":                         {Service: "vpn", IsGlobal: false},
	"vod":                         {Service: "vod", IsGlobal: false},
	"quota":                       {Service: "quota", IsGlobal: true},
	"ecs_ops":                     {Service: "ecs_ops", IsGlobal: true},
	"as_ops":                      {Service: "as_ops", IsGlobal: true},
	"account_management":          {Service: "account_management", IsGlobal: true},
	"account_management_byteplus": {Service: "account_management_byteplus", IsGlobal: true},
	"bandwidthquota":              {Service: "bandwidthquota", IsGlobal: true},
	"psa_manager":                 {Service: "psa_manager", IsGlobal: true},
	"dc_controller":               {Service: "dc_controller", IsGlobal: false},
	"eps_platform_trade":          {Service: "eps_platform_trade", IsGlobal: false},
	"eps_platform_fund":           {Service: "eps_platform_fund", IsGlobal: false},
	"commercialization":           {Service: "commercialization", IsGlobal: true},
	"veecp_openapi":               {Service: "veecp_openapi", IsGlobal: false},
	"orgnization":                 {Service: "orgnization", IsGlobal: true},
	"coze":                        {Service: "coze", IsGlobal: true},
	"sec_agent":                   {Service: "sec_agent", IsGlobal: true},
	"sec_intelligent_dev":         {Service: "sec_intelligent_dev", IsGlobal: true},
	"vegame":                      {Service: "vegame", IsGlobal: false},
	"acep":                        {Service: "acep", IsGlobal: false},
	"private_zone":                {Service: "private_zone", IsGlobal: true},
	"sqs":                         {Service: "sqs", IsGlobal: false},
	"resourcecenter":              {Service: "resourcecenter", IsGlobal: true},
	"aiotvideo":                   {Service: "aiotvideo", IsGlobal: true},
	"apig":                        {Service: "apig", IsGlobal: false},
	"bmq":                         {Service: "bmq", IsGlobal: false},
	"bytehouse_ce":                {Service: "bytehouse_ce", IsGlobal: false},
	"cloudmonitor":                {Service: "cloudmonitor", IsGlobal: false},
	"emr":                         {Service: "emr", IsGlobal: false},
	"ga":                          {Service: "ga", IsGlobal: true},
	"graph":                       {Service: "graph", IsGlobal: false},
	"gtm":                         {Service: "gtm", IsGlobal: true},
	"hbase":                       {Service: "hbase", IsGlobal: false},
	"metakms":                     {Service: "metakms", IsGlobal: false},
	"na":                          {Service: "na", IsGlobal: true},
	"resource_share":              {Service: "resource_share", IsGlobal: true},
	"speech_saas_prod":            {Service: "speech_saas_prod", IsGlobal: true},
	"tag":                         {Service: "tag", IsGlobal: true},
	"vefaas_dev":                  {Service: "vefaas_dev", IsGlobal: false},
	"vms":                         {Service: "vms", IsGlobal: false},
	"eco_partner":                 {Service: "eco_partner", IsGlobal: true},
	"smc":                         {Service: "smc", IsGlobal: true},
	"livesaas":                    {Service: "livesaas", IsGlobal: true},
	"insight":                     {Service: "insight", IsGlobal: true},
	"aidap":                       {Service: "aidap", IsGlobal: false},
	"cbr":                         {Service: "cbr", IsGlobal: false},
	"veenedge":                    {Service: "veenedge", IsGlobal: true},
	"arkclaw":                     {Service: "arkclaw", IsGlobal: false},
	"i18n_openapi":                {Service: "i18n_openapi", IsGlobal: true},
	"config":                      {Service: "config", IsGlobal: true},
	"milvus":                      {Service: "milvus", IsGlobal: false},
	"dramart":                     {Service: "dramart", IsGlobal: true},
	"partner":                     {Service: "partner", IsGlobal: true},
	"clawsentry":                  {Service: "clawsentry", IsGlobal: false},
	"efs":                         {Service: "efs", IsGlobal: false},
	"cpaas":                       {Service: "cpaas", IsGlobal: true},
	"cloudcontrol":                {Service: "cloudcontrol", IsGlobal: false},
	"vikingdb":                    {Service: "vikingdb", IsGlobal: false},
	"volcsms":                     {Service: "volcsms", IsGlobal: true},
	"id":                          {Service: "id", IsGlobal: false},
	"tidb":                        {Service: "tidb", IsGlobal: false},
	"origin_defence":              {Service: "origin_defence", IsGlobal: false},
	"pca":                         {Service: "pca", IsGlobal: true},
	"inframanager":                {Service: "inframanager", IsGlobal: false},
	"mse":                         {Service: "mse", IsGlobal: false},
	"agentkit":                    {Service: "agentkit", IsGlobal: false},
	"sandbox":                     {Service: "sandbox", IsGlobal: false},
	"live":                        {Service: "live", IsGlobal: true},
	"audio_drama":                 {Service: "audio_drama", IsGlobal: false},
}

func standardizeDomainServiceCode(serviceCode string) string {
	return strings.ReplaceAll(strings.ToLower(serviceCode), "_", "-")
}

// GetDefaultEndpointByServiceInfo retrieves the default endpoint for a given service and region.
//
// This function takes in the service name and region code, and returns a pointer to the default
// endpoint string. It checks if the service has a global endpoint or a region-specific endpoint.
// If neither is found, it returns a pointer to the default endpoint.
//
// Parameters:
// - service: The name of the service for which to retrieve the endpoint.
// - regionCode: The region code to look up the region-specific endpoint.
// - customBootstrapRegion: The map which keys are bootstrapping region code and values are empty struct.
// Returns:
// - *string: A pointer to the endpoint string. It could be a global endpoint, a region-specific
// endpoint, or a default endpoint if the specified service or region does not have a defined endpoint.
//
// Example:
//
//	endpoint := GetDefaultEndpointByServiceInfo("exampleService", "cn-beijing", nil)
//
// Note: Ensure the `defaultEndpoint` map is properly populated with service and region endpoint
// information before calling this function.
func GetDefaultEndpointByServiceInfo(service string, regionCode string,
	customBootstrapRegion map[string]struct{}, useDualStack *bool, logger volcengine.Logger) *string {

	debug(logger, fmt.Sprintf("GetDefaultEndpointByServiceInfo start, service: %s, region: %s", service, regionCode))

	resultEndpoint := endpoint

	// service and region are concatenated into the host name below, reject
	// anything that could alter the host structure and fall back to the
	// fixed default endpoint.
	if err := endpoints.ValidateServiceAndRegion(service, regionCode); err != nil {
		if logger != nil {
			logger.Warn(fmt.Sprintf("[Endpoint] invalid service %q or region %q, falling back to default endpoint %q: %v", service, regionCode, resultEndpoint, err))
		}
		return &resultEndpoint
	}

	if !inBootstrapRegionList(regionCode, customBootstrapRegion) {
		debug(logger, fmt.Sprintf("region %s not in bootstrap region list, use default endpoint: %s", regionCode, resultEndpoint))
		return &resultEndpoint
	}

	defaultEndpointInfo, sExist := defaultEndpoint[service]
	if !sExist {
		debug(logger, fmt.Sprintf("service %s not found in default endpoint map, use default endpoint: %s", service, resultEndpoint))
		return &resultEndpoint
	}

	suffix := endpointSuffix
	if hasEnableDualStack(useDualStack) {
		suffix = dualstackEndpointSuffix
		debug(logger, fmt.Sprintf("dual stack enabled, use suffix: %s", suffix))
	}

	if defaultEndpointInfo.IsGlobal {
		debug(logger, fmt.Sprintf("service %s is global", service))
		if len(defaultEndpointInfo.GlobalEndpoint) > 0 {
			resultEndpoint = defaultEndpointInfo.GlobalEndpoint
			debug(logger, fmt.Sprintf("use predefined global endpoint: %s", resultEndpoint))
			return &resultEndpoint
		}
		resultEndpoint = standardizeDomainServiceCode(service) + suffix
		debug(logger, fmt.Sprintf("use constructed global endpoint: %s", resultEndpoint))
		return &resultEndpoint
	}

	// regional endpoint
	debug(logger, fmt.Sprintf("service %s is regional", service))
	regionEndpointMp := defaultEndpointInfo.RegionEndpointMap
	if regionEndpointMp != nil {
		regionEndpointStr, rExist := regionEndpointMp[regionCode]
		if rExist {
			resultEndpoint = regionEndpointStr
			debug(logger, fmt.Sprintf("found predefined regional endpoint for region %s: %s", regionCode, resultEndpoint))
			return &resultEndpoint
		}
	}

	resultEndpoint = standardizeDomainServiceCode(service) + separator + regionCode + suffix
	debug(logger, fmt.Sprintf("use constructed regional endpoint: %s", resultEndpoint))
	return &resultEndpoint

}

var bootstrapRegion = map[string]struct{}{
	regionCodeCNBeijingAutoDriving:  {},
	regionCodeAPSouthEast2:          {},
	regionCodeAPSouthEast3:          {},
	regionCodeCNShanghaiAutoDriving: {},
	regionCodeCNBeijingSelfdrive:    {},
}

func inBootstrapRegionList(regionCode string, customBootstrapRegion map[string]struct{}) bool {
	regionCode = strings.TrimSpace(regionCode)
	bsRegionListPath := os.Getenv("VOLC_BOOTSTRAP_REGION_LIST_CONF")
	if len(bsRegionListPath) > 0 {
		f, err := ioutil.ReadFile(filepath.Clean(bsRegionListPath))
		if err == nil {
			for _, l := range strings.Split(string(f), "\n") {
				l = strings.TrimSpace(l)
				if len(l) == 0 {
					continue
				}
				if l == regionCode {
					return true
				}
			}
		}
	}

	if len(bootstrapRegion) > 0 {
		_, ok := bootstrapRegion[regionCode]
		if ok {
			return ok
		}
	}

	if len(customBootstrapRegion) > 0 {
		_, ok := customBootstrapRegion[regionCode]
		return ok
	}

	return false
}

func hasEnableDualStack(useDualStack *bool) bool {
	if useDualStack == nil {
		return os.Getenv("VOLC_ENABLE_DUALSTACK") == "true"
	}
	return *useDualStack
}

func debug(logger volcengine.Logger, args ...interface{}) {
	if logger != nil {
		logger.DebugByLevel(volcengine.LogDebugWithEndpoint, append([]interface{}{"[Endpoint]"}, args...)...)
	}
}
