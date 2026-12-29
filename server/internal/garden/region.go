package garden

import "strings"

// fahrenheit reports whether people keeping this timezone read °F. Only the
// default follows it; a saved choice always wins.
func fahrenheit(zone string) bool {
	for _, p := range []string{"US/", "America/Indiana/", "America/Kentucky/", "America/North_Dakota/"} {
		if strings.HasPrefix(zone, p) {
			return true
		}
	}
	switch zone {
	case "America/New_York", "America/Detroit", "America/Chicago", "America/Menominee", "America/Denver", "America/Boise", "America/Phoenix",
		"America/Los_Angeles", "America/Anchorage", "America/Juneau", "America/Sitka", "America/Metlakatla", "America/Yakutat", "America/Nome", "America/Adak",
		"America/Puerto_Rico", "America/St_Thomas", "America/Nassau", "America/Cayman", "Pacific/Honolulu", "Pacific/Guam", "Pacific/Saipan", "Pacific/Pago_Pago",
		"America/Indianapolis", "America/Louisville", "America/Fort_Wayne", "EST5EDT", "CST6CDT", "MST7MDT", "PST8PDT":
		return true
	}
	return false
}
