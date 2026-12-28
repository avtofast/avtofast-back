package translit

import "testing"

func TestToCyrillic(t *testing.T) {
	cases := map[string]string{
		"Yo'l harakati qoidalari":                "Йўл ҳаракати қоидалари",
		"ta'sir, o‘qish, g‘ildirak":              "таъсир, ўқиш, ғилдирак",
		"eslatma, mashq, yechim, choy":           "эслатма, машқ, ечим, чой",
		"SHU YERDA":                              "ШУ ЕРДА",
		"mototsiklga, dvigatel, avtomobil":       "мотоциклга, двигатель, автомобил",
		"harakatsiz":                             "ҳаракатсиз",
		"M1 va N2 toifali":                       "M1 ва N2 тоифали",
		"<b>%d ta savol</b> /dars @avtofast_bot": "<b>%d та савол</b> /dars @avtofast_bot",
		"Telegram orqali, avtofast.uz":           "Telegram орқали, avtofast.uz",
		"A va C belgilar, B esa yo'q":            "A ва C белгилар, B эса йўқ",
		"{n} ta bilet":                           "{n} та билет",
	}
	for in, want := range cases {
		if got := ToCyrillic(in); got != want {
			t.Errorf("ToCyrillic(%q) = %q, want %q", in, got, want)
		}
	}
}
