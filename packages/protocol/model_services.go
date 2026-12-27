package protocol

import "strings"

// ModelService is a service Kaji's own agent can be pointed at by name.
type ModelService struct {
	ID   string
	Name string
	// Mark names its logo when that is not the ID.
	Mark string
	// Mainland means the service's address for mainland China, where it has another one for the rest of the world.
	Mainland bool
	// API is one of the KajiAgentAPI values and BaseURL what KajiAgentOptionBaseURL takes, empty for the vendors the agent knows by the API.
	API     string
	BaseURL string
	// KeyURL is the page where an account's keys are made, empty for a program on the user's own computer, which needs none.
	KeyURL string
}

// ModelServices are the services offered by name. Each speaks the named API at the address itself and lists its models there.
var ModelServices = []ModelService{
	{ID: "openai", Name: "OpenAI", API: KajiAgentAPIChat, KeyURL: "https://platform.openai.com/api-keys"},
	{ID: "anthropic", Name: "Anthropic", API: KajiAgentAPIAnthropic, KeyURL: "https://platform.claude.com/settings/keys"},
	{ID: "gemini", Name: "Google Gemini", API: KajiAgentAPIChat, BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", KeyURL: "https://aistudio.google.com/apikey"},
	{ID: "xai", Name: "xAI", API: KajiAgentAPIChat, BaseURL: "https://api.x.ai/v1", KeyURL: "https://console.x.ai"},
	{ID: "everyapi", Name: "EveryAPI", API: KajiAgentAPIGateway, BaseURL: "https://api.everyapi.ai/v1", KeyURL: "https://everyapi.ai"},
	{ID: "openrouter", Name: "OpenRouter", API: KajiAgentAPIChat, BaseURL: "https://openrouter.ai/api/v1", KeyURL: "https://openrouter.ai/settings/keys"},
	{ID: "deepseek", Name: "DeepSeek", API: KajiAgentAPIChat, BaseURL: "https://api.deepseek.com", KeyURL: "https://platform.deepseek.com/api_keys"},
	{ID: "kimi", Name: "Kimi", API: KajiAgentAPIChat, BaseURL: "https://api.moonshot.ai/v1", KeyURL: "https://platform.kimi.ai/console/api-keys"},
	{ID: "kimi-cn", Name: "Kimi", Mark: "kimi", Mainland: true, API: KajiAgentAPIChat, BaseURL: "https://api.moonshot.cn/v1", KeyURL: "https://platform.kimi.com/console/api-keys"},
	{ID: "zai", Name: "Z.ai", API: KajiAgentAPIChat, BaseURL: "https://api.z.ai/api/paas/v4", KeyURL: "https://z.ai/manage-apikey/apikey-list"},
	{ID: "zhipu", Name: "Zhipu GLM", Mainland: true, API: KajiAgentAPIChat, BaseURL: "https://open.bigmodel.cn/api/paas/v4", KeyURL: "https://bigmodel.cn/usercenter/proj-mgmt/apikeys"},
	{ID: "qwen", Name: "Qwen", API: KajiAgentAPIChat, BaseURL: "https://dashscope-intl.aliyuncs.com/compatible-mode/v1", KeyURL: "https://modelstudio.console.alibabacloud.com"},
	{ID: "qwen-cn", Name: "Qwen", Mark: "qwen", Mainland: true, API: KajiAgentAPIChat, BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", KeyURL: "https://bailian.console.aliyun.com/?tab=model"},
	{ID: "minimax", Name: "MiniMax", API: KajiAgentAPIChat, BaseURL: "https://api.minimax.io/v1", KeyURL: "https://platform.minimax.io/console/keys"},
	{ID: "minimax-cn", Name: "MiniMax", Mark: "minimax", Mainland: true, API: KajiAgentAPIChat, BaseURL: "https://api.minimaxi.com/v1", KeyURL: "https://platform.minimax.cn/console/keys"},
	{ID: "volcengine", Name: "Volcengine Ark", API: KajiAgentAPIChat, BaseURL: "https://ark.cn-beijing.volces.com/api/v3", KeyURL: "https://console.volcengine.com/ark"},
	{ID: "siliconflow", Name: "SiliconFlow", Mark: "siliconcloud", Mainland: true, API: KajiAgentAPIChat, BaseURL: "https://api.siliconflow.cn/v1", KeyURL: "https://cloud.siliconflow.cn/account/ak"},
	{ID: "mistral", Name: "Mistral", API: KajiAgentAPIChat, BaseURL: "https://api.mistral.ai/v1", KeyURL: "https://console.mistral.ai/api-keys"},
	{ID: "groq", Name: "Groq", API: KajiAgentAPIChat, BaseURL: "https://api.groq.com/openai/v1", KeyURL: "https://console.groq.com/keys"},
	{ID: "cerebras", Name: "Cerebras", API: KajiAgentAPIChat, BaseURL: "https://api.cerebras.ai/v1", KeyURL: "https://cloud.cerebras.ai"},
	{ID: "together", Name: "Together AI", API: KajiAgentAPIChat, BaseURL: "https://api.together.xyz/v1", KeyURL: "https://api.together.ai/settings/api-keys"},
	{ID: "fireworks", Name: "Fireworks AI", API: KajiAgentAPIChat, BaseURL: "https://api.fireworks.ai/inference/v1", KeyURL: "https://app.fireworks.ai/settings/users/api-keys"},
	{ID: "nvidia", Name: "NVIDIA", API: KajiAgentAPIChat, BaseURL: "https://integrate.api.nvidia.com/v1", KeyURL: "https://build.nvidia.com/settings/api-keys"},
	{ID: "huggingface", Name: "Hugging Face", API: KajiAgentAPIChat, BaseURL: "https://router.huggingface.co/v1", KeyURL: "https://huggingface.co/settings/tokens"},
	{ID: "ollama", Name: "Ollama", API: KajiAgentAPIChat, BaseURL: "http://127.0.0.1:11434/v1"},
	{ID: "lmstudio", Name: "LM Studio", API: KajiAgentAPIChat, BaseURL: "http://127.0.0.1:1234/v1"},
}

// Logo is the name of the service's logo.
func (s ModelService) Logo() string {
	if s.Mark != "" {
		return s.Mark
	}
	return s.ID
}

// ModelServiceByID returns the service with the ID.
func ModelServiceByID(id string) (ModelService, bool) {
	for _, s := range ModelServices {
		if s.ID == id {
			return s, true
		}
	}
	return ModelService{}, false
}

// ModelServiceAt returns the service whose address is baseURL. Without an address it is the vendor that api stands for.
func ModelServiceAt(api, baseURL string) (ModelService, bool) {
	at := func(raw string) string { return strings.TrimRight(strings.TrimSpace(raw), "/") }
	want := at(baseURL)
	if want == "" {
		if api == KajiAgentAPIAnthropic {
			return ModelServiceByID("anthropic")
		}
		return ModelServiceByID("openai")
	}
	for _, s := range ModelServices {
		if strings.EqualFold(at(s.BaseURL), want) {
			return s, true
		}
	}
	return ModelService{}, false
}
