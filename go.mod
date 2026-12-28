module github.com/otfabric/adsctl

go 1.26.0

require (
	github.com/eclipse/paho.mqtt.golang v1.5.2
	github.com/otfabric/go-ads v0.24.0
	github.com/otfabric/go-ads/adsmqtt v0.1.0
	github.com/spf13/cobra v1.10.2
	github.com/spf13/pflag v1.0.9
	golang.org/x/term v0.47.0
)

require (
	github.com/gorilla/websocket v1.5.3 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/otfabric/go-ads/adsserial v0.1.0
	github.com/otfabric/go-serial v0.7.0
	golang.org/x/net v0.55.0 // indirect
	golang.org/x/sync v0.19.0 // indirect
	golang.org/x/sys v0.49.0 // indirect
)

replace github.com/otfabric/go-ads => /private/tmp/claude-501/s/467861358036/scratchpad/gt25

replace github.com/otfabric/go-ads/adsserial => /private/tmp/claude-501/s/467861358036/scratchpad/serialmod
