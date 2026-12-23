package serverctl

import "github.com/KevinTCoughlin/mc-dad-server/internal/properties"

// propertyValue returns the value of key in a Java .properties file, read
// the way java.util.Properties.load reads server.properties for the server.
func propertyValue(data, key string) (value string, found bool) {
	return properties.Value(data, key)
}
