package notification

import "testing"

func TestAndroidChannelAndSound(t *testing.T) {
	cases := []struct {
		name    string
		data    map[string]string
		channel string
		sound   string
		def     bool
	}{
		{"nil data uses defaults", nil, "high_importance_channel", "default", true},
		{"plain push uses defaults", map[string]string{"event_type": "x"}, "high_importance_channel", "default", true},
		{"booking channel with chime", map[string]string{"android_channel_id": "booking_channel_v2", "sound": "booking_alert"}, "booking_channel_v2", "booking_alert", false},
		{"booking channel without sound", map[string]string{"android_channel_id": "booking_channel_v2"}, "booking_channel_v2", "default", true},
		{"sound alone is ignored", map[string]string{"sound": "booking_alert"}, "high_importance_channel", "default", true},
	}
	for _, c := range cases {
		ch, snd, def := androidChannelAndSound(c.data)
		if ch != c.channel || snd != c.sound || def != c.def {
			t.Errorf("%s: got (%q,%q,%v) want (%q,%q,%v)", c.name, ch, snd, def, c.channel, c.sound, c.def)
		}
	}
}
