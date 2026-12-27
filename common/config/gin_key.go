package config

const (
	GinRequestBodyKey          = "cached_request_body"
	GinProcessedBodyKey        = "processed_request_body"
	GinProcessedBodyIsVertexAI = "processed_body_is_vertexai"
	GinRawMapBodyKey           = "raw_map_body"

	GinProcessedBytesKey        = "processed_request_bytes"
	GinProcessedBytesIsVertexAI = "processed_bytes_is_vertexai"

	// Bedrock 响应指纹保真：provider 侧把上游原始响应暂存到 gin.Context，
	// 由 relay 层的响应写入函数按需取用，从而只影响 Bedrock 渠道。
	GinBedrockRawResponseBodyKey = "bedrock_raw_response_body" // 非流式：上游原始响应字节

	// GinPassThroughHeaders 通用上游响应头透传：provider 侧把过滤后的上游响应头（http.Header）
	// 暂存到此 key，由 relay 层的 applyPassThroughHeaders 在 WriteHeader 之前写入下游。
	// Bedrock（x-amzn-*）与 Claude 官方（anthropic-ratelimit-* 等）共用此 key。
	GinPassThroughHeaders = "passthrough_headers"

	// GinUpstreamRequestIdKey 暂存上游 request-id（string）。用途已不止 gin 键：
	//   1. relay 层以 X-Upstream-Request-Id 回写下游（不直透上游原始头，避免覆盖本地追踪 ID）；
	//   2. relay_util.WithUpstreamRequestID 以它为 context.WithValue 的 key，把值带入异步落库。
	// 改名/删除前需一并评估这两处，勿当成纯临时 gin 键处理。
	GinUpstreamRequestIdKey = "upstream_request_id"

	// GinRawResponseBodyKey 通用的非流式响应字节透传：provider 在确认无需改写响应
	// （尤其是无模型映射需要改 model）时，把上游原始响应字节暂存到此 key，
	// 由 responseJsonClient 直接写回客户端，保留字段顺序 / 未知字段 / model 原名。
	// 与 Bedrock 专用字节 key 的区别：供 Claude 官方等渠道复用。
	GinRawResponseBodyKey = "raw_response_body"

	// GinRawPassThroughAllowedKey 由 relay 层在「入口协议 == provider 输出协议、响应会原样直返」
	// 的分支设置，作为 provider 暂存 GinRawResponseBodyKey 的前置许可。
	// 原因：OpenAI 的 CreateChatCompletion / CreateResponses 会被 responses/claude/search 等
	// 异协议兼容路径复用（响应还要经 ToResponses / convertOpenAIResponseToClaude 等结构体转换），
	// 此时若字节透传就会把 chat 字节当作目标协议返回，造成协议错乱。故仅在同构直返分支放行。
	GinRawPassThroughAllowedKey = "raw_passthrough_allowed"

	// GinUpstreamUsageChunkForwardedKey 标记本次流式请求中，上游的原生 usage-only chunk
	// （choices: [] 且带 usage）已按原字节透传给客户端。relay 层据此跳过自行拼装的 usage chunk，
	// 避免重复发送并保留上游的 id / model / created 及未知字段。
	GinUpstreamUsageChunkForwardedKey = "upstream_usage_chunk_forwarded"
)
