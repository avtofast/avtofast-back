package bot

import (
	"fmt"
	"strings"
	"sync"

	"github.com/avtofast/avtofast-back/pkg/translit"
)

// Bot languages. Uzbek (Latin) is the default; Uzbek Cyrillic and Russian
// for learners who chose them in the app, Russian also for those whose
// Telegram is in Russian.
const (
	langUz = "uz"
	langOz = "oz" // Uzbek, Cyrillic script: the Uzbek texts transliterated
	langRu = "ru"
)

// langOf picks the learner's language: what they chose in the app (prefs),
// else their Telegram language.
func langOf(prefs, telegramLang string) string {
	switch {
	case prefs == "ru":
		return langRu
	case prefs == "uz-Cyrl-UZ":
		return langOz
	case prefs != "":
		return langUz
	case strings.HasPrefix(strings.ToLower(telegramLang), "ru"):
		return langRu
	}
	return langUz
}

var texts = map[string]map[string]string{
	langUz: {
		"share_phone":      "📱 Raqamni yuborish",
		"later":            "Keyinroq",
		"ask_phone":        "📱 Telefon raqamingizni yuboring — natijalaringiz shu raqamga saqlanadi, telefon almashsa ham yo'qolmaydi.",
		"phone_later":      "Mayli, keyinroq ham qo'shishingiz mumkin.",
		"own_phone_only":   "Iltimos, o'zingizning raqamingizni pastdagi tugma orqali yuboring.",
		"phone_saved":      "✅ Rahmat, raqamingiz saqlandi.",
		"menu_diagnostic":  "🎯 <b>Avval bilim darajangizni aniqlaymiz.</b>\n16 ta savol, taxminan 8 daqiqa. Natijaga qarab shaxsiy reja tuziladi.",
		"menu_lesson":      "📚 <b>Bugungi darsingiz tayyor.</b>\nTakrorlash, zaif mavzular va aralash savollar — taxminan 15 daqiqa.",
		"no_app_url":       "\n\n<i>Ilova manzili hali sozlanmagan.</i>",
		"btn_lesson":       "📚 Bugungi dars",
		"btn_diagnostic":   "🎯 Diagnostikani boshlash",
		"btn_open_app":     "🏠 Ilovani ochish",
		"btn_reminder":     "⏰ Eslatma vaqti",
		"btn_reminder_off": "🔕 O'chirish",
		"ask_reminder":     "⏰ Har kuni qaysi vaqtda eslatay? (Toshkent vaqti)",
		"reminders_off_ok": "Eslatmalar o'chirildi",
		"reminders_off":    "🔕 Eslatmalar o'chirildi. Qayta yoqish uchun: /eslatma",
		"saved":            "Saqlandi",
		"reminder_set":     "✅ Har kuni soat <b>%s</b> da eslataman — agar o'sha kuni hali mashq qilmagan bo'lsangiz.",
		"help": "<b>Avtofast</b> — haydovchilik guvohnomasi nazariy imtihoniga yodlab emas, tushunib tayyorlanish.\n\n" +
			"/dars — bugungi dars\n/eslatma — har kungi eslatma vaqti\n/start — boshidan\n\n" +
			"Rasmiy imtihon: 20 ta savol, 25 daqiqa, kamida 18 ta to'g'ri javob.",
		"hello":      "Assalomu alaykum! 👋",
		"hello_name": "Assalomu alaykum, %s! 👋",
		"welcome": "\n\n<b>Avtofast</b> — haydovchilik guvohnomasi imtihoniga yodlab emas, <b>tushunib</b> tayyorlanish uchun.\n\n" +
			"1️⃣ 8 daqiqalik diagnostika — bilimingizni aniqlaymiz\n" +
			"2️⃣ Har kuni ~15 daqiqalik shaxsiy dars — zaif mavzularingizdan\n" +
			"3️⃣ Xato qilgan savollar o'z vaqtida qaytadi — esdan chiqmaydi",
		"rem_diagnostic":    "Bilim darajangizni hali aniqlamadik. 16 ta savol — 8 daqiqa, keyin shaxsiy reja tayyor bo'ladi.",
		"rem_due":           "<b>%d ta savol</b> takrorlashni kutmoqda. Hozir takrorlasangiz, uzoq esda qoladi 🧠",
		"rem_lesson":        "Bugungi darsingiz tayyor — %d ta savol, taxminan 15 daqiqa.",
		"rem_streak":        "\n\n🔥 %d kunlik seriyangizni uzmang!",
		"rem_btn_diag":      "🎯 Diagnostikani boshlash",
		"rem_btn_due":       "🔁 Takrorlash",
		"rem_btn_lesson":    "📚 Darsni boshlash",
		"login_expired":     "⌛ Bu kirish havolasi eskirgan. Brauzerda «Telegram orqali kirish»ni qaytadan bosing.",
		"login_ask":         "🔐 <b>Brauzer orqali kirish</b>\n\nQurilma: %s\n\nBu siz bo'lsangiz — tasdiqlang. Havolani boshqa birov yuborgan bo'lsa, <b>tasdiqlamang</b>: u akkauntingizga kirib oladi.",
		"login_yes":         "✅ Ha, kirish",
		"login_no":          "❌ Men emas",
		"login_stale_short": "Havola eskirgan",
		"login_stale":       "⌛ Bu so'rov allaqachon hal qilingan yoki eskirgan.",
		"login_ok_short":    "Tasdiqlandi",
		"login_ok":          "✅ Tasdiqlandi. Brauzerga qayting — u o'zi ochiladi.",
		"login_no_short":    "Rad etildi",
		"login_rejected":    "🛑 Kirish rad etildi. Hech narsa o'zgarmadi.",
		"browser":           "Brauzer",
		"cmd_start":         "Boshlash",
		"cmd_lesson":        "Bugungi dars",
		"cmd_reminder":      "Eslatma vaqti",
		"cmd_help":          "Yordam",
	},
	langRu: {
		"share_phone":      "📱 Отправить номер",
		"later":            "Позже",
		"ask_phone":        "📱 Отправьте номер телефона — ваши результаты сохранятся на нём и не потеряются, даже если смените телефон.",
		"phone_later":      "Хорошо, номер можно добавить позже.",
		"own_phone_only":   "Пожалуйста, отправьте свой номер кнопкой ниже.",
		"phone_saved":      "✅ Спасибо, номер сохранён.",
		"menu_diagnostic":  "🎯 <b>Сначала определим ваш уровень.</b>\n16 вопросов, около 8 минут. По результату составим личный план.",
		"menu_lesson":      "📚 <b>Урок на сегодня готов.</b>\nПовторение, слабые темы и вопросы вперемешку — около 15 минут.",
		"no_app_url":       "\n\n<i>Адрес приложения ещё не настроен.</i>",
		"btn_lesson":       "📚 Урок на сегодня",
		"btn_diagnostic":   "🎯 Пройти диагностику",
		"btn_open_app":     "🏠 Открыть приложение",
		"btn_reminder":     "⏰ Время напоминания",
		"btn_reminder_off": "🔕 Выключить",
		"ask_reminder":     "⏰ Во сколько напоминать каждый день? (по Ташкенту)",
		"reminders_off_ok": "Напоминания выключены",
		"reminders_off":    "🔕 Напоминания выключены. Включить снова: /eslatma",
		"saved":            "Сохранено",
		"reminder_set":     "✅ Буду напоминать каждый день в <b>%s</b> — если в этот день вы ещё не занимались.",
		"help": "<b>Avtofast</b> — подготовка к теоретическому экзамену на права: не зубрить, а понимать.\n\n" +
			"/dars — урок на сегодня\n/eslatma — время ежедневного напоминания\n/start — начать сначала\n\n" +
			"Официальный экзамен: 20 вопросов, 25 минут, не меньше 18 правильных ответов.",
		"hello":      "Здравствуйте! 👋",
		"hello_name": "Здравствуйте, %s! 👋",
		"welcome": "\n\n<b>Avtofast</b> — подготовка к экзамену на права: не зубрить, а <b>понимать</b>.\n\n" +
			"1️⃣ Диагностика за 8 минут — определим ваш уровень\n" +
			"2️⃣ Каждый день ~15 минут — личный урок по слабым темам\n" +
			"3️⃣ Вопросы с ошибками возвращаются вовремя — и запоминаются",
		"rem_diagnostic":    "Мы ещё не определили ваш уровень. 16 вопросов — 8 минут, и личный план готов.",
		"rem_due":           "<b>%d вопр.</b> ждут повторения. Повторите сейчас — запомнится надолго 🧠",
		"rem_lesson":        "Урок на сегодня готов — %d вопросов, около 15 минут.",
		"rem_streak":        "\n\n🔥 Не прерывайте серию: %d дн. подряд!",
		"rem_btn_diag":      "🎯 Пройти диагностику",
		"rem_btn_due":       "🔁 Повторить",
		"rem_btn_lesson":    "📚 Начать урок",
		"login_expired":     "⌛ Ссылка для входа устарела. Нажмите «Войти через Telegram» в браузере ещё раз.",
		"login_ask":         "🔐 <b>Вход через браузер</b>\n\nУстройство: %s\n\nЕсли это вы — подтвердите. Если ссылку прислал кто-то другой, <b>не подтверждайте</b>: он получит доступ к вашему аккаунту.",
		"login_yes":         "✅ Да, войти",
		"login_no":          "❌ Это не я",
		"login_stale_short": "Ссылка устарела",
		"login_stale":       "⌛ Этот запрос уже обработан или устарел.",
		"login_ok_short":    "Подтверждено",
		"login_ok":          "✅ Подтверждено. Вернитесь в браузер — он откроется сам.",
		"login_no_short":    "Отклонено",
		"login_rejected":    "🛑 Вход отклонён. Ничего не изменилось.",
		"browser":           "Браузер",
		"cmd_start":         "Начать",
		"cmd_lesson":        "Урок на сегодня",
		"cmd_reminder":      "Время напоминания",
		"cmd_help":          "Помощь",
	},
}

// cyrillicTexts is the Uzbek catalogue in Cyrillic, made once on first use.
var cyrillicTexts = sync.OnceValue(func() map[string]string {
	oz := make(map[string]string, len(texts[langUz]))
	for k, v := range texts[langUz] {
		oz[k] = translit.ToCyrillic(v)
	}
	return oz
})

// tr is a message in the learner's language, formatted with args if any.
func tr(lang, key string, args ...any) string {
	catalogue := texts[lang]
	if lang == langOz {
		catalogue = cyrillicTexts()
	}
	s, ok := catalogue[key]
	if !ok {
		s = texts[langUz][key]
	}
	if len(args) > 0 {
		return fmt.Sprintf(s, args...)
	}
	return s
}
