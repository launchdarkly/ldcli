package analytics

import "log"

type LogClientFn struct{}

func (fn LogClientFn) Tracker(_ string, _ string, _ bool) Tracker {
	return &LogClient{}
}

type LogClient struct{}

func (c *LogClient) SendCommandRunEvent(properties map[string]interface{}) {
	log.Printf("SendCommandRunEvent, properties: %v", properties)
}
func (c *LogClient) SendCommandCompletedEvent(outcome string) {
	log.Printf("SendCommandCompletedEvent, outcome: %v", outcome)
}
func (c *LogClient) SendSetupStepStartedEvent(step string) {
	log.Printf("SendSetupStepStartedEvent, step: %v", step)
}
func (c *LogClient) SendSetupSDKSelectedEvent(sdk string) {
	log.Printf("SendSetupSDKSelectedEvent, sdk: %v", sdk)
}
func (c *LogClient) SendSetupFlagToggledEvent(on bool, count int, duration_ms int64) {
	log.Printf("SendSetupFlagToggledEvent, count: %v", count)
}
func (c *LogClient) SendSignupStartedEvent(method string) {
	log.Printf("SendSignupStartedEvent, method: %v", method)
}
func (c *LogClient) SendSignupCompletedEvent(newAccount bool) {
	log.Printf("SendSignupCompletedEvent, newAccount: %v", newAccount)
}
func (c *LogClient) SendClaimCompletedEvent() {
	log.Printf("SendClaimCompletedEvent")
}
func (c *LogClient) SendDevServerUIEvent(name string, properties map[string]interface{}) {
	log.Printf("SendDevServerUIEvent, name: %s, properties: %v", name, properties)
}
func (a *LogClient) Wait() {}
