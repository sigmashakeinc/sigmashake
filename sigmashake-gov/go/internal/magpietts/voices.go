package magpietts

import "strings"

const VoicePrefix = "Magpie-Multilingual."

const NarrationLocale = "EN-US"

var NarrationVoices = []string{
	VoicePrefix + NarrationLocale + ".Aria",
	VoicePrefix + NarrationLocale + ".Jason",
	VoicePrefix + NarrationLocale + ".Leo",
	VoicePrefix + NarrationLocale + ".Mia",
	VoicePrefix + NarrationLocale + ".Ray",
	VoicePrefix + NarrationLocale + ".Sofia",
}

var GreetingVoices = map[string][]string{
	"JA-JP": {voiceID("JA-JP", "Isabela"), voiceID("JA-JP", "Ray")},
	"KO-KR": {voiceID("KO-KR", "Aria"), voiceID("KO-KR", "Diego"), voiceID("KO-KR", "Pascal"), voiceID("KO-KR", "Ray")},
	"HI-IN": {voiceID("HI-IN", "Leo"), voiceID("HI-IN", "Pascal"), voiceID("HI-IN", "Sofia")},
	"DE-DE": {voiceID("DE-DE", "Diego"), voiceID("DE-DE", "Jason"), voiceID("DE-DE", "Leo"), voiceID("DE-DE", "Pascal"), voiceID("DE-DE", "Ray")},
	"FR-FR": {voiceID("FR-FR", "Pascal"), voiceID("FR-FR", "Mia"), voiceID("FR-FR", "Louise")},
	"PT-BR": {voiceID("PT-BR", "Diego"), voiceID("PT-BR", "Isabela")},
	"ES-US": {voiceID("ES-US", "Diego"), voiceID("ES-US", "Isabela")},
	"AR":    {voiceID("AR", "Jason"), voiceID("AR", "Ray"), voiceID("AR", "Sofia")},
}

type GreetingText struct {
	Locale string
	Text   string
}

var GreetingTexts = []GreetingText{
	{"JA-JP", "こんにちは"},
	{"KO-KR", "안녕하세요"},
	{"HI-IN", "नमस्ते"},
	{"DE-DE", "Hallo"},
	{"FR-FR", "Bonjour"},
	{"PT-BR", "Olá"},
	{"ES-US", "Hola"},
	{"AR", "السلام عليكم"},
}

func voiceID(locale, speaker string) string { return VoicePrefix + locale + "." + speaker }

func VoiceLocale(id string) (string, bool) {
	rest, ok := strings.CutPrefix(id, VoicePrefix)
	if !ok {
		return "", false
	}
	locale, speaker, ok := strings.Cut(rest, ".")
	if !ok || locale == "" || speaker == "" || strings.Contains(speaker, ".") {
		return "", false
	}
	return locale, true
}

func IsNarrationVoice(id string) bool {
	for _, v := range NarrationVoices {
		if v == id {
			return true
		}
	}
	return false
}

func IsGreetingVoice(id string) bool {
	locale, ok := VoiceLocale(id)
	if !ok {
		return false
	}
	for _, v := range GreetingVoices[locale] {
		if v == id {
			return true
		}
	}
	return false
}

func GreetingAllowed(voice, text string) bool {
	if !IsGreetingVoice(voice) {
		return false
	}
	locale, _ := VoiceLocale(voice)
	for _, g := range GreetingTexts {
		if g.Locale == locale && g.Text == text {
			return true
		}
	}
	return false
}

func LanguageCode(locale string) string {
	lang, region, ok := strings.Cut(locale, "-")
	if !ok {
		return strings.ToLower(locale)
	}
	return strings.ToLower(lang) + "-" + strings.ToUpper(region)
}
