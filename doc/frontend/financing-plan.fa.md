# پنل مدیریت طرح‌های تامین مالی (Financing Plan)

## محدوده

طرح تامین مالی (Financing Plan) شیوهٔ بازپرداخت یک نوع اعتبار را تعریف می‌کند: تعداد قسط، اینکه قسط اول هنگام خرید پرداخت می‌شود یا نه، و زمان سررسید هر قسط. این مفهوم از Policy Maker مستقل است. در فاز ۳، درخواست و تأیید پذیرنده به شناسهٔ دقیق نسخه متصل است. این تأیید جای کنترل کانال، شعبه، وضعیت تجاری پذیرنده یا قواعد اعتباری مشتری را نمی‌گیرد.

## دسترسی‌ها

تمام مسیرها زیر `/api/v1` و پشت Gateway هستند. هویت ادمین از Context احراز‌شده خوانده می‌شود و هیچ Actor ID در Body ارسال نمی‌شود.

| Permission | کاربرد |
| --- | --- |
| `bnpl:financingplans:read:any` | مشاهده طرح‌ها و نسخه‌ها |
| `bnpl:financingplans:manage:any` | ساخت طرح و نسخه، انتشار، فعال‌سازی و بازنشستگی |

Identity و FC باید این دو Permission را در کاتالوگ خود ثبت کنند.

## APIها

| Method | Path |
| --- | --- |
| GET | `/admin/financing-plans` (پارامترهای `status`، `credit_kind`، `limit` بین ۱ تا ۱۰۰ و `after_code`) |
| POST | `/admin/financing-plans` |
| GET | `/admin/financing-plans/{financing_plan_id}` |
| POST | `/admin/financing-plans/{financing_plan_id}/versions` |
| GET | `/admin/financing-plans/{financing_plan_id}/versions/{financing_plan_version_id}` |
| POST | `/admin/financing-plans/{financing_plan_id}/versions/{financing_plan_version_id}/publish` |
| POST | `/admin/financing-plans/{financing_plan_id}/versions/{financing_plan_version_id}/activate` |
| POST | `/admin/financing-plans/{financing_plan_id}/retire` |

برای هر درخواست `POST` در جدول، هدر `Idempotency-Key` با یک UUID
استانداردِ غیرصفر اجباری است. بعد از قطع ارتباط یا پایان مهلت، همان UUID و
همان داده را دوباره بفرستید. سرور نتیجهٔ اولیه را برمی‌گرداند، حتی اگر در
این فاصله نسخه فعال عوض شده باشد. برای نمایش وضعیت فعلی طرح، آن را با
`GET` دوباره بخوانید؛ نتیجهٔ بازپخش وضعیت جدید طرح نیست.
برای عملیات عمدی جدید، از جمله فعال‌کردن نسخهٔ منتشرشدهٔ دیگری، UUID جدید
بسازید. تکرار کلید با ورودی، عملیات یا کاربر دیگر
`409 IDEMPOTENCY_CONFLICT` می‌دهد.

پاسخ‌ها در envelope معمول پروژه‌اند؛ `meta.code` برای خواندن `FINANCING_PLAN_RETRIEVED` و برای تغییر `FINANCING_PLAN_CONFIGURED` است. ساخت طرح و نسخه با `201` پاسخ داده می‌شود. لیست خالی `200` با `plans: []` است. `next_after_code` را به‌عنوان `after_code` صفحهٔ بعد بفرستید؛ در صفحهٔ آخر وجود ندارد.

### ساخت طرح

```json
{ "code": "pay_in_4_upfront", "name": "پرداخت در ۴ قسط با قسط اول در لحظه خرید", "credit_kind": "pay_in_installments", "catalog_visible": true, "catalog_requestable": true }
```

`code` یکتا و به‌شکل `^[a-z][a-z0-9_]{0,63}$` است؛ تکراری بودن `409` می‌دهد. `credit_kind` باید یکی از انواع اعتبار ثبت‌شده باشد. طرح جدید `draft` است و نسخه ندارد. پیش‌فرض `catalog_visible` برابر `true` و پیش‌فرض `catalog_requestable` برابر `false` است. طرح پنهان را نمی‌توان درخواست‌پذیر کرد.

### ساخت نسخه

```json
{ "installment_count": 4, "initial_payment_required": true }
```

`schedule` اختیاری است؛ اگر ارسال نشود برنامهٔ ماهانهٔ استاندارد ساخته می‌شود. هر عنصر `schedule.installments[]` شامل `sequence`، `due_kind` (`at_purchase`، `months_after_purchase` همراه با `months`، یا `next_jalali_month_start`) است. تعداد قسط باید با نوع اعتبار سازگار باشد (۱ برای `pay_next_month`؛ ۳، ۴ و ۵ برای `pay_in_installments`) و `initial_payment_required` باید با وجود `at_purchase` در قسط اول یکی باشد، وگرنه `400`.

نمونه‌ها: ماهانه (۱ قسط، بدون پیش‌پرداخت)، ۳ قسط بدون پیش‌پرداخت، ۴ قسط با قسط اول هنگام خرید، ۵ قسط بدون پیش‌پرداخت، ۵ قسط با پیش‌پرداخت. هیچ‌کدام خودکار فعال نمی‌شوند.

### چرخهٔ عمر

1. نسخه به‌صورت پیش‌نویس ساخته می‌شود (`published: false`).
2. `publish` نسخه را برای همیشه تغییرناپذیر می‌کند. انتشار دوباره `409` است. برای تغییر شرایط، نسخهٔ جدید بسازید.
3. `activate` یک نسخهٔ منتشرشده را `current_version` طرح می‌کند و طرح را `active` می‌کند. با نسخهٔ منتشرشدهٔ جدیدتر می‌توان دوباره فراخوانی کرد. نسخهٔ پیش‌نویس، طرح بازنشسته، و نوع اعتبار غیرفعال `409` می‌دهند.
4. `retire` طرح را بازنشسته می‌کند (نهایی و idempotent). طرح و نسخه‌ها برای تاریخچه قابل خواندن می‌مانند.

## نمایش و تأیید نسخه برای پذیرنده

- `GET /api/v1/merchant/financing-eligibilities`: چهار وضعیت را جدا نمایش دهید: `visible` (قابل مشاهده)، `requestable` (امکان درخواست)، `approved` (همین نسخه تأیید شده)، `enabled` (آمادگی محلی پذیرنده). حتی `enabled` نیز تضمین خرید برای مشتری، شعبه یا کانال مشخص نیست.
- برای `POST /api/v1/merchant/financing-eligibilities`، `financing_plan_code`، `financing_plan_version_id` همان نسخه‌ای که کاربر دیده و `command_id` غیرصفر را بفرستید. درخواست به‌معنی تأیید نیست.
- تصمیم ادمین نیز `financing_plan_version_id`، `command_id` و `reason_codes` را می‌گیرد. تکرار دقیق همان فرمان نتیجهٔ اولیه را برمی‌گرداند، نه وضعیت فعلی. برای عمل جدید UUID تازه بسازید. برای طرحِ نمایان اما غیرقابل‌درخواست (مانند طرح ماهانهٔ پیش‌فرض)، تأیید صریح ادمین می‌تواند بدون درخواست خودِ پذیرنده ثبت شود.
- تغییر نامِ نمایشی تأیید نسخه را عوض نمی‌کند. فعال شدن نسخهٔ جدید به تأیید جدید نیاز دارد؛ وضعیت نسخهٔ قبلی نباید به آن منتقل شود. قرارداد قبلی با نسخهٔ خودش باقی می‌ماند.
- فعال‌سازی و خرید جدید با زمان‌بندی خارج از توان موتور فعلی پذیرفته نمی‌شود. موتور فعلی اقساط متوالی بر مبنای ماه جلالی (با یا بدون قسط اول هنگام خرید) و یک پرداخت در آغاز ماه جلالی بعد را اجرا می‌کند.

## نکتهٔ انواع اعتبار

انواع اعتبار اکنون در جدول `credit_kinds` ثبت می‌شوند و علاوه بر `pay_in_installments` و `pay_next_month` نوع جدید فقط با Migration، ثبت در کد و ثبت Evaluator مربوط قابل فعال‌سازی است. جزئیات در [Financing Plan](../architecture/financing-plan.md).
