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
		"menu_lesson":      "📚 <b>Bugungi darsingiz tayyor.</b>\nTakrorlash, zaif mavzular va aralash savollar.",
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
			"/dars — bugungi dars\n/premium — Premium olish\n/eslatma — har kungi eslatma vaqti\n/start — boshidan\n\n" +
			"Rasmiy imtihon: 20 ta savol, 25 daqiqa, kamida 18 ta to'g'ri javob.",
		"hello":      "Assalomu alaykum! 👋",
		"hello_name": "Assalomu alaykum, %s! 👋",
		"welcome": "\n\n<b>Avtofast</b> — haydovchilik guvohnomasi imtihoniga yodlab emas, <b>tushunib</b> tayyorlanish uchun.\n\n" +
			"1️⃣ 8 daqiqalik diagnostika — bilimingizni aniqlaymiz\n" +
			"2️⃣ Har kuni shaxsiy dars — zaif mavzularingizdan\n" +
			"3️⃣ Xato qilgan savollar o'z vaqtida qaytadi — esdan chiqmaydi",
		"rem_diagnostic":    "Bilim darajangizni hali aniqlamadik. 16 ta savol — 8 daqiqa, keyin shaxsiy reja tayyor bo'ladi.",
		"rem_due":           "<b>%d ta savol</b> takrorlashni kutmoqda. Hozir takrorlasangiz, uzoq esda qoladi 🧠",
		"rem_lesson":        "Bugungi darsingiz tayyor — %d ta savol, taxminan %d daqiqa.",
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
		"cmd_premium":       "Premium olish",
		"btn_premium":       "⭐ Premium",
		"pay_soon":          "Premium sotuvi tez orada ochiladi.",
		"pay_offer":         "⭐ <b>Avtofast Premium</b>\n\n🎧 Savollarga oddiy tilda audio izohlar\n🎬 Vaziyatni ko'rsatib beradigan qisqa videolar\n🌐 O'zbek va rus tillarida\n\nMuddatni tanlang:",
		"pay_plan":          "%d kun — %s so'm",
		"pay_card":          "💳 <b>%d kun — %s so'm</b>\n\nShu kartaga o'tkazing:\n<code>%s</code>\n%s\n\n1️⃣ Payme, Click yoki bank ilovangizdan <b>aniq %s so'm</b> o'tkazing\n2️⃣ Chek rasmini <b>shu chatga</b> yuboring\n\nTo'lovni tekshirishimiz bilan Premium ochiladi va shu yerda xabar beramiz.",
		"pay_copy":          "📋 Karta raqamini nusxalash",
		"pay_other":         "↩️ Boshqa muddat",
		"pay_receipt_ok":    "✅ Chekingiz qabul qilindi.\n\nTo'lovni tekshirishimiz bilan Premium ochiladi va shu yerda xabar beramiz.",
		"pay_in_review":     "⏳ Chekingiz tekshirilmoqda. Natijasini shu yerda yozamiz.",
		"pay_send_receipt":  "To'lagan bo'lsangiz, chek rasmini (skrinshotini) shu chatga yuboring. Karta raqami yana kerak bo'lsa, pastdagi tugmani bosing.",
		"pay_show_card":     "💳 Karta raqami",
		"pay_bad_file":      "Chekni rasm yoki PDF qilib yuboring, hajmi 10 MB dan oshmasin.",
		"pay_approved":      "🎉 <b>To'lovingiz tasdiqlandi, rahmat!</b>\n\nPremium %s gacha ochiq.",
		"pay_rejected":      "❌ <b>To'lovingiz tasdiqlanmadi.</b>",
		"pay_reason":        "Sabab: %s",
		"pay_resend":        "Xato bo'lgan bo'lsa, to'g'ri chekni shu chatga qayta yuboring.",
		"cmd_start":         "Boshlash",
		"cmd_lesson":        "Bugungi dars",
		"cmd_reminder":      "Eslatma vaqti",
		"cmd_help":          "Yordam",
		"battle_call":       "⚔️ <b>%s sizni bellashuvga chaqirdi.</b>\n\nIkkalangizga bir xil 10 ta savol. Kim ko'p to'g'ri javob bersa, o'sha yutadi.",
		"battle_joined":     "⚔️ <b>%s chaqiruvingizni qabul qildi va sizni kutmoqda.</b>",
		"battle_rematch":    "⚔️ <b>%s siz bilan yana bellashmoqchi.</b>",
		"battle_closed":     "Bu bellashuv tugagan yoki bekor qilingan. Ilovada o'zingiz yangisini boshlashingiz mumkin.",
		"battle_own":        "Bu sizning chaqiruvingiz. Havolani do'stingizga yuboring.",
		"battle_somebody":   "Do'stingiz",
		"btn_battle":        "⚔️ Bellashuvga kirish",
		"btn_battles":       "⚔️ Bellashuvni ochish",
		"btn_support":       "✍️ Bizga yozish",
		"support_ask":       "✍️ <b>Savolingizni shu yerga yozing.</b>\n\nRasm yoki skrinshot ham yuborishingiz mumkin. Javob shu chatga keladi.",
		"support_cancel":    "↩️ Menyuga qaytish",
		"support_received":  "✅ Savolingiz qabul qilindi. Javobni shu yerga yozamiz.",
		"support_failed":    "Savolingiz hozir yetib bormadi. Birozdan keyin qayta yuboring.",
		"support_answer":    "💬 <b>Avtofast jamoasi javobi</b>",
	},
	langRu: {
		"share_phone":      "📱 Отправить номер",
		"later":            "Позже",
		"ask_phone":        "📱 Отправьте номер телефона — ваши результаты сохранятся на нём и не потеряются, даже если смените телефон.",
		"phone_later":      "Хорошо, номер можно добавить позже.",
		"own_phone_only":   "Пожалуйста, отправьте свой номер кнопкой ниже.",
		"phone_saved":      "✅ Спасибо, номер сохранён.",
		"menu_diagnostic":  "🎯 <b>Сначала определим ваш уровень.</b>\n16 вопросов, около 8 минут. По результату составим личный план.",
		"menu_lesson":      "📚 <b>Урок на сегодня готов.</b>\nПовторение, слабые темы и вопросы вперемешку.",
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
			"/dars — урок на сегодня\n/premium — купить Premium\n/eslatma — время ежедневного напоминания\n/start — начать сначала\n\n" +
			"Официальный экзамен: 20 вопросов, 25 минут, не меньше 18 правильных ответов.",
		"hello":      "Здравствуйте! 👋",
		"hello_name": "Здравствуйте, %s! 👋",
		"welcome": "\n\n<b>Avtofast</b> — подготовка к экзамену на права: не зубрить, а <b>понимать</b>.\n\n" +
			"1️⃣ Диагностика за 8 минут — определим ваш уровень\n" +
			"2️⃣ Каждый день личный урок по слабым темам\n" +
			"3️⃣ Вопросы с ошибками возвращаются вовремя — и запоминаются",
		"rem_diagnostic":    "Мы ещё не определили ваш уровень. 16 вопросов — 8 минут, и личный план готов.",
		"rem_due":           "<b>%d вопр.</b> ждут повторения. Повторите сейчас — запомнится надолго 🧠",
		"rem_lesson":        "Урок на сегодня готов — %d вопросов, около %d минут.",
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
		"cmd_premium":       "Купить Premium",
		"btn_premium":       "⭐ Premium",
		"pay_soon":          "Продажа Premium скоро откроется.",
		"pay_offer":         "⭐ <b>Avtofast Premium</b>\n\n🎧 Аудиообъяснения к вопросам простыми словами\n🎬 Короткие видео, где показана вся ситуация\n🌐 На узбекском и русском языках\n\nВыберите срок:",
		"pay_plan":          "%d дн. — %s сум",
		"pay_card":          "💳 <b>%d дн. — %s сум</b>\n\nПереведите на эту карту:\n<code>%s</code>\n%s\n\n1️⃣ Переведите <b>ровно %s сум</b> через Payme, Click или приложение банка\n2️⃣ Отправьте фото чека <b>в этот чат</b>\n\nКак только проверим платёж, Premium откроется, и мы напишем вам здесь.",
		"pay_copy":          "📋 Скопировать номер карты",
		"pay_other":         "↩️ Другой срок",
		"pay_receipt_ok":    "✅ Чек получен.\n\nКак только проверим платёж, Premium откроется, и мы напишем вам здесь.",
		"pay_in_review":     "⏳ Ваш чек проверяется. Результат напишем здесь.",
		"pay_send_receipt":  "Если вы уже оплатили, отправьте фото (скриншот) чека в этот чат. Если снова нужен номер карты, нажмите кнопку ниже.",
		"pay_show_card":     "💳 Номер карты",
		"pay_bad_file":      "Отправьте чек как фото или PDF, не больше 10 МБ.",
		"pay_approved":      "🎉 <b>Платёж подтверждён, спасибо!</b>\n\nPremium открыт до %s.",
		"pay_rejected":      "❌ <b>Платёж не подтверждён.</b>",
		"pay_reason":        "Причина: %s",
		"pay_resend":        "Если это ошибка, отправьте правильный чек в этот чат ещё раз.",
		"cmd_start":         "Начать",
		"cmd_lesson":        "Урок на сегодня",
		"cmd_reminder":      "Время напоминания",
		"cmd_help":          "Помощь",
		"battle_call":       "⚔️ <b>%s вызывает вас на поединок.</b>\n\nОбоим одинаковые 10 вопросов. Побеждает тот, у кого больше верных ответов.",
		"battle_joined":     "⚔️ <b>%s принимает ваш вызов и ждёт вас.</b>",
		"battle_rematch":    "⚔️ <b>%s хочет сразиться с вами ещё раз.</b>",
		"battle_closed":     "Этот поединок уже закончился или отменён. В приложении можно начать новый.",
		"battle_own":        "Это ваш вызов. Отправьте ссылку другу.",
		"battle_somebody":   "Ваш друг",
		"btn_battle":        "⚔️ Начать поединок",
		"btn_battles":       "⚔️ Открыть поединки",
		"btn_support":       "✍️ Написать нам",
		"support_ask":       "✍️ <b>Напишите свой вопрос сюда.</b>\n\nМожно отправить и фото или скриншот. Ответ придёт в этот чат.",
		"support_cancel":    "↩️ Вернуться в меню",
		"support_received":  "✅ Вопрос получен. Ответим вам здесь.",
		"support_failed":    "Сейчас вопрос не дошёл. Отправьте его ещё раз чуть позже.",
		"support_answer":    "💬 <b>Ответ команды Avtofast</b>",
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
