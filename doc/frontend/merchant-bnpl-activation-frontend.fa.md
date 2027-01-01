# راهنمای اتصال پنل پذیرنده به فرایند فعال‌سازی BNPL (V1)

- مخاطب: تیم Frontend و Agent پیاده‌ساز پنل Merchant؛ بخش ۲ دستور اجرایی طراحی UI و پیاده‌سازی گام‌به‌گام است، بخش‌های ۳ تا ۱۲ قرارداد فنی و معیار تحویل‌اند.
- شاخه: `feat/person-shared-credit-v1-20261124`
- مبنای بررسی کد: [`4974193f`](https://github.com/parstis/bnpl-backend/commit/4974193fd5fbfbd6b1d1fb082803cde4d6d8e685)، ۳۰ دسامبر ۲۰۲۶
- مرجع قرارداد: Router، handler، DTO، UseCase، wiring، مدل و تست‌های همین نسخه؛ این سند طرح API جدید نیست.
- دامنه: فعال‌سازی فروش اقساطی برای پذیرندهٔ حقیقی یا حقوقی با ثبت‌نام پایهٔ کامل در Merchant Service، با یا بدون شعبهٔ فیزیکی. این سند جایگزین راهنمای قبلی همین مسیر Point است، نه مسیر Participation مبتنی بر Outlet.
- وضعیت انتشار: **پیش‌انتشار؛ همهٔ APIهای تجاری این سند در هر دو Build توسعه و تولید ثبت شده‌اند** و مسیرهای جدید در Envoy محلی و Hamravesh تعریف شده‌اند. یکسان‌بودن route به معنی آماده‌بودن محیط، داده، permission یا سرویس بیرونی نیست. بخش ۱۰ پیش‌نیازهای عملیاتی را مشخص می‌کند.

> **تصمیم جدید (۳۰ دسامبر):** Onboarding با فعال شدن Point منتخب تکمیل می‌شود؛ ساخت Payment Link اجباری نیست. پذیرنده حقیقی و حقوقی با یا بدون شعبه می‌تواند درخواست ثبت کند. اگر شرکت به اختیار امضای معتبر نیاز دارد، blocker صریح را نمایش دهید و از فرض نمایندگی اپراتور پنل خودداری کنید. پس از پذیرش معتبر Master یا Annex، Worker سمت سرور پیشروی را ادامه می‌دهد؛ فرانت لازم نیست باز بماند. وضعیت فعلی را پس از بازگشت از GET بخوانید، برای انتظار یا خطای موقت «در حال بررسی/قابل ادامه» نمایش دهید، نه نیاز به تأیید دستی خودکار. کاربر فقط انتخاب طرح‌های متعدد، رضایت به سند دقیق یا ساخت لینک اختیاری را صریح انجام می‌دهد.

## ۱. مرز محصول و مفاهیم

پذیرنده قبلاً ثبت‌نام کرده است. فرانت در Wizard BNPL نباید اطلاعات هویتی، محل کسب، لوگو، شماره شبا/کارت، اطلاعات بانکی یا مجوزهای ثبت‌نام پایه را دوباره از او بخواهد. ورود به این مسیر مستلزم وب‌سایت نیست؛ کانال شبکهٔ اجتماعی معتبر و ثبت‌شده کافی است. در این نسخه شعبه یا Outlet ساختگی نسازید، QR/POS، درگاه یکپارچه و احراز مستقل اینماد/مالکیت شبکهٔ اجتماعی را به فرم اجباری تبدیل نکنید.

| مفهوم | معنی و مرجع |
| --- | --- |
| Merchant / `external_merchant_id` | پذیرندهٔ ثبت‌شده؛ Merchant Service مرجع اطلاعات پایه و کانال‌های فروش، Gateway مرجع Workspace مجاز |
| `merchant_profile.id` | شناسهٔ محلی پروفایل BNPL؛ با شناسهٔ خارجی Merchant یکی نیست |
| Sales Channel / `sales_channel_id` | شناسهٔ پایدار و opaque کانال واقعی (وب‌سایت یا شبکهٔ اجتماعی)، متعلق به Merchant Service؛ لزوماً UUID نیست |
| Acceptance Point / `acceptance_point_id` | شناسهٔ UUID نقطهٔ پذیرش مستقل در BNPL برای کانال و مقصد ثبت‌شده؛ با شناسهٔ کانال یا Outlet یکی نیست |
| Purchase Channel | نوع ابزار خرید در BNPL؛ در این مسیر `payment_link`؛ با Sales Channel خارجی یکی نیست |
| Master Agreement | قرارداد اصلی در سطح پذیرنده؛ یک قرارداد مؤثر معتبر می‌تواند برای درخواست‌های بعدی استفاده شود |
| Point Annex | پیوست مستقل شرایط تجاری Point و طرح/نسخه و approval revision مشخص؛ سند واقعی PDF |
| Financing Plan / `financing_plan_version_id` | طرح اعتباری و نسخهٔ دقیق اعطاشده؛ با انتخاب نوع ابزار پذیرش فرق دارد |
| Financial Core (FC) | مرجع حقیقت مالی و مقصد تسویه؛ صرف صدور لینک یا وجود قرارداد، مجوز مالی نیست |

همهٔ مبالغ مالی باید از Backend و در واحد/ارز اعلام‌شده خوانده شوند. مقدار کمیسیون، سقف خرید، تعداد اقساط و زمان‌بندی تسویه را در UI ثابت یا محاسبهٔ تجاری نکنید. اگر کانال جدید لازم است، ثبت/ویرایش آن را در پنل Merchant انجام دهید و سپس دادهٔ مرجع را تازه کنید. کانال جایگزین با شناسهٔ جدید را مانند ویرایش ضمنی Point قبلی تلقی نکنید.

### قابلیت‌ها در نسخهٔ بررسی‌شده

| قابلیت | واقعیت در کد |
| --- | --- |
| بازکردن Draft، انتخاب کانال، Seal و بازیابی Status | REST مشترک Dev/Prod |
| چند درخواست مستقل | هر Draft دقیقاً یک کانال؛ چند Draft بسته‌شده و حداکثر یک Draft باز در هر Merchant؛ `start_new=true` و `application_id` قابل استفاده |
| پیشبرد خودکار | فرمان REST `advance`؛ تولید/مؤثرکردن قراردادها، binding Point، اعطای صلاحیت و فعال‌سازی با کنترل پیش‌شرط‌ها |
| طرح‌ها | یک طرح واجد شرایط به‌صورت خودکار؛ چند طرح با انتخاب صریح یک یا چند نسخهٔ دقیق از پاسخ `advance` |
| تولید PDF Master و Annex | Gotenberg و ذخیرهٔ خصوصی؛ صدور خودکار با `advance`؛ رضایت هر سند مستقل و صریح |
| شرایط تجاری Point | سقف مبلغ/مدت، ارز، محصولات مجاز، کمیسیون و تسویه در Annex دقیق هر طرح تثبیت می‌شوند |
| فعال‌سازی Point | خودکار با `advance` پس از مؤثرشدن همهٔ Annexهای طرح‌های منتخب؛ فرمان مستقل activate نیز باقی است |
| انتشار و مدیریت لینک | Merchant Payment Link مشترک برای Acceptance Point؛ انتشار صریح کاربر و انتخاب طرح در Checkout |
| تعلیق، بازگشت به readiness و خاتمهٔ Point | REST مستقل Merchant/Admin؛ resume فعال‌سازی مستقیم نیست |
| بررسی استثنا | صف، جزئیات، تاریخچه و فرمان review ادمین؛ پنل Merchant فقط وضعیت و پیشبرد مجاز خودش |
| خرید خریدار | مسیر مستقل؛ طرح از لینک، ارز و حدود خرید از Annex معتبر و سیاست جاری |
| قطعیت عملیاتی | تست محیط واقعی Merchant/Gateway/FC/Gotenberg لازم است؛ Fake جای تأیید محیط واقعی نیست |

## ۲. طراحی و پیاده‌سازی گام‌به‌گام Wizard در UI (الزام تحویل فرانت)

هدف: پذیرنده بدون دانستن نام API، وضعیت حقوقی یا زیرساخت مالی، همیشه بداند **کدام قدم را طی کرده، الان کجای فرایند است، چه کاری باید انجام دهد و چه قدم‌هایی باقی مانده‌اند**. این بخش دستور مستقیم برای Agent پیاده‌ساز است؛ کل گردش را در UI بسازید، نه صرفاً یک صفحهٔ JSON status یا مجموعه‌ای از فرم‌های مستقل. قراردادهای HTTP بخش‌های بعدی بدون تغییر معتبرند.

### ۲.۱. نمایش پیشرفت Wizard و نمونهٔ پیشنهادی Stepper

- در Wizard BNPL یک نمایش قابل‌فهم از مراحل و پیشرفت (Stepper یا الگوی معادل) ارائه کنید. نمونهٔ موردنظر صاحب محصول، یک فهرست راست‌به‌چپ با آیکون کنار هر قدم، خط رابط و CTA اصلی است. این فقط **نمونهٔ پیشنهادی بصری** است؛ جهت عمودی/افقی، نحوهٔ قرارگیری آیکون و خط، محل CTA و چیدمان موبایل/دسکتاپ به تشخیص تیم Frontend و سیستم طراحی خودشان است. الزام محصول فقط فهم روشن مراحل تکمیل‌شده، جاری و باقی‌مانده و اقدام بعدی است.
- قدم‌های انجام‌شده، جاری و آینده باید وضعیت بصری متمایز داشته باشند؛ در نمونهٔ ارسالی، تکمیل‌شده آبی با تیک، جاری آبی پررنگ و آینده خاکستری کم‌رنگ است. از همین ایده یا معادل متناسب با Design System استفاده کنید. قدم آینده غیرقابل ورود مستقیم است؛ برای مرحله معلق/خطادار توضیح جداگانه بدهید و تکمیل ساختگی نشان ندهید. تفاوت فقط با رنگ نباشد؛ متن/آیکون مناسب نیز داشته باشد.
- بالای Stepper عبارت «مرحلهٔ X از ۵» یا هنگام اتمام «۵ از ۵ مرحله تکمیل شد»؛ X از قدم جاری و تعداد اتمام از تطبیق شواهد سرور به دست می‌آید، نه از یک counter محلی. اگر کاربر بعداً برگردد، مرحلهٔ واقعی همان Draft را نشان دهید. در زمان loading، skeleton و «در حال دریافت وضعیت فعال‌سازی» را نمایش دهید، **نه وضعیت ساختگی صفر یا پیشرفت جدید**.
- در موبایل و دسکتاپ، نمایش پیشرفت و CTA مرحلهٔ جاری قابل دسترسی و responsive باشند؛ جزئیات layout و جهت Stepper در اختیار تیم Frontend است. اگر نمای فشرده انتخاب شد، کاربر همچنان بتواند همهٔ پنج عنوان و وضعیت هرکدام را مشاهده کند. پشتیبانی RTL، keyboard/focus و `aria-current="step"` برای قدم جاری و وضعیت disabled واقعی لازم است. متن پیشنهادی CTA اولیه «شروع فعال‌سازی»، سپس «ادامه فعال‌سازی» یا CTA اختصاصی همان قدم است.
- هیچ عنوانی از نمونهٔ بصری که بیرون از دامنه BNPL است کپی نکنید (تعریف کسب‌وکار، بارگذاری مجدد مدارک، شعبهٔ حضوری و مانند آن). تصویر فقط مرجع چیدمان و نمایش پیشرفت است. پنج قدم واقعی این محصول در جدول بعد آمده‌اند. اطلاعات پایه از Merchant Service گرفته شده و از کاربر تکرار نمی‌شود.

نمونهٔ غیرالزام‌آور متنی (فقط برای فهم وضعیت‌ها، نه تجویز چیدمان؛ نمای حالتی که کانال ثبت و Seal شده، Master در انتظار پذیرش است؛ فونت و فاصله‌ها با طراحی موجود):

```text
              فعال‌سازی فروش اقساطی
                 مرحله ۲ از ۵
    ✓  انتخاب کانال فروش              [آبی / انجام‌شده]
    │  خط رابط آبی
    ●  قرارداد اصلی                   [آبی پررنگ / جاری]
    ┊
    ○  انتخاب طرح و ابزار پذیرش       [خاکستری / آینده]
    ┊
    ○  پیوست شرایط تجاری              [خاکستری / آینده]
    ┊
    ○  فعال‌سازی و دریافت لینک        [خاکستری / آینده]

          قرارداد اصلی آماده مطالعه است
          [مشاهده و پذیرش قرارداد]
```

### ۲.۲. پنج قدم و نگاشت دقیق پیشرفت به شواهد Backend

`current_stage` و `waiting_for` مرحلهٔ جاری را تعیین می‌کنند؛ `completed_stages`، وضعیت اسناد، Point منتخب و flags شواهد اتمام‌اند. نگاشت زیر **قرارداد نمایشی** است و enum جدید Backend نیست. در هر refresh همین محاسبه را روی پاسخ تازه اجرا کنید. اگر مرحله‌ای از یک درخواست قبلی مؤثر است (مثلاً Master)، همان قدم را «انجام‌شده» نشان دهید و فرم تکراری نسازید. هرگاه اطلاعات برای اثبات اتمام کافی نیست، UI باید «در انتظار» یا «وضعیت نامشخص» باشد، نه موفقیت.

| قدم و عنوان در UI | مرحله‌های سرور برای محتوای جاری | شواهد تکمیل و نشان انجام‌شده |
| --- | --- | --- |
| ۱. انتخاب کانال فروش | `open_draft`، `select_sales_channel`، `seal_draft` | `draft_sealed` و `draft.sealed=true` برای همان Draft؛ انتخاب کانال به‌تنهایی تکمیل قدم نیست. |
| ۲. قرارداد اصلی | `profile_pending`، `merchant_profile_blocked`، `master_issuance_pending`، `master_acceptance`، `master_activation_pending` | `completed_stages` شامل `master_effective`؛ در صورت دسترسی، `master_agreement.effective=true`. Acknowledgment به‌تنهایی کافی نیست. |
| ۳. انتخاب طرح و ابزار پذیرش | `acceptance_point_pending`، `acceptance_point_blocked`، `eligibility_pending`؛ `waiting_for=plan_selection` یا `no_eligible_plan` | `financing_eligibility_approved` و grantهای جاری approved متعلق به Point با `selected=true`؛ اگر یک طرح خودکار اعطا شد، قدم بدون کلیک اضافه کامل می‌شود. |
| ۴. پیوست شرایط تجاری | `annex_issuance_pending`، `annex_acceptance`، `annex_activation_pending` | `annex_effective` برای تمام grantهای منتخب؛ نه صرف صدور PDF یا پذیرش یکی از چند سند. |
| ۵. فعال‌سازی | `point_activation_pending`، `onboarding_complete` | `onboarding_complete=true` و سابقهٔ فعال‌سازی Point منتخب (`point_activated`). ساخت لینک بعد از اتمام اختیاری است؛ آمادگی جاری فروش جدا نمایش داده شود. |

جدول بالا برای فرایند **اولیه** است (`onboarding_complete=false`). اگر سرور `onboarding_complete=true` برای همان Point منتخب را بازگرداند، Stepper تاریخی پنج قدم انجام‌شده دارد حتی اگر `current_stage` به‌علت تعلیق یا تغییر شرایط حقوقی به مرحلهٔ قبلی برگشته باشد. در این حالت، مرحلهٔ نیازمند اقدام و وضعیت فعلی را در بخش جداگانهٔ «وضعیت فروش و اقدامات لازم» نشان دهید؛ تیک تاریخی را معادل اعتبار جاری قرارداد/طرح یا اجازهٔ فروش ندانید.

اگر `application_review.status` مسدودکننده است، قدم فعلی را با وضعیت «نیازمند بررسی» / «درخواست رد شده» مشخص کنید؛ قدم‌های انجام‌شده باقی بمانند و CTA ادامه غیرمجاز حذف شود. اگر `agreement_documents_access=restricted` است، عدم نمایش متادیتا لزوماً به معنای صادر نشدن قرارداد نیست؛ برای پیشرفت از `completed_stages` قابل مشاهده استفاده کنید ولی امکان مطالعه/پذیرش را جعل نکنید.

### ۲.۳. اجرای واقعی قدم‌ها (به ترتیب برای Agent فرانت)

**ورود و ادامه بعد از خروج:**

1. بعد از احراز هویت و انتخاب Workspace معتبر، `GET /api/v1/merchant/onboarding/status` (§۵) را اجرا کنید. اگر `application_id` از URL همان درخواست دارید، در query بفرستید؛ در غیر این صورت پیش‌نویس باز یا آخرین Draft را از پاسخ بگیرید.
2. Stepper و CTA را بر اساس جدول بالا رندر کنید. اگر Draft وجود ندارد و action `open_draft` و P-SUBMIT برقرار است، «شروع فعال‌سازی»؛ اگر وجود دارد و تکمیل تاریخی نشده، «ادامه فعال‌سازی» در صورت مجاز بودن؛ اگر تکمیل شده، «مدیریت فروش اقساطی». فقط به‌دنبال کلیک شروع و نیاز به Draft، `POST /api/v1/merchant/onboarding/draft` با Key اجرا شود. اگر draft موجود/sealed است تکرار open لازم نیست. `draft.id` را برای resume نگه دارید؛ نه شناسهٔ Point یا Merchant.
3. پس از هر فرمان، پاسخ واقعی و `GET status?application_id=...` را بخوانید. اگر draft sealed است و در مرحلهٔ خودکار یا offer طرح‌هاست، `advance` همان درخواست را یک‌بار اجرا کنید. `advance.onboarding_status` و `waiting_for` را برای نمایش نقطه توقف انسانی حفظ کنید؛ GET به تنهایی کاتالوگ offer را نمی‌دهد. اگر پاسخ GET و advance متفاوت شدند، مرحله و شواهد جدید را دوباره ارزیابی کنید، تصمیم قدیمی را ارسال نکنید.

**قدم ۱ | انتخاب کانال فروش**

- عنوان: «از کجا به مشتریانتان می‌فروشید؟»؛ توضیح: «یکی از کانال‌های فروش ثبت‌شده را انتخاب کنید.» کارت‌ها نام کانال، نوع/نماد شبکه، handle یا آدرس وب‌سایت و وضعیت را نمایش دهند؛ `display_name` اگر null بود از handle/آدرس معتبر استفاده کنید، نه نام ساختگی. ID را به‌عنوان عنوان کاربر نشان ندهید. برای انتخاب فقط `status=active`؛ کارت‌های غیرفعال/retired در صورت نمایش disabled باشند.
- `GET /api/v1/merchant/onboarding/sales-channels?page_size=50` (§۶.۲)، بدون body/Key. `data.next_page_token` را در صورت وجود با همان `page_size` دنبال کنید تا همه گزینه‌ها قابل مشاهده باشند؛ می‌توانید «نمایش بیشتر» داشته باشید. Search محلی فقط روی گزینه‌های بارگیری‌شده، نه ادعای جست‌وجوی کامل سمت سرور. انتخاب را با `sales_channel_id` پایدار نگه دارید. صفحهٔ خالی واقعی (`200`، `items=[]` و بدون cursor بعدی) / نبود گزینهٔ فعال: راهنمای ثبت یا فعال‌کردن کانال در Merchant Panel و «بررسی مجدد». `503` را لیست خالی معنا نکنید؛ دکمهٔ retry با حفظ Draft. اگر تنها یک کانال است نیز انتخاب/تأیید صریح کاربر لازم است.
- CTA «تأیید کانال و ادامه» پس از انتخاب، action مجاز و P-SUBMIT؛ خلاصهٔ کانال و توضیح اینکه بعد از ارسال قابل تغییر نیست را در همان قدم نمایش دهید. `PUT /api/v1/merchant/onboarding/draft/sales-channel` با `{application_id, expected_revision, sales_channel_id}` و Key؛ پس از موفقیت، با revision پاسخ و Key مستقل فرمان `POST /api/v1/merchant/onboarding/draft/seal` با `{application_id, expected_revision}` را اجرا کنید، صرفاً وقتی کاربر ارسال نهایی کانال را تأیید کرده و وضعیت اجازهٔ Seal می‌دهد (اگر confirmation در همان CTA کامل است، صفحهٔ اضافی نسازید). اگر کانال قبلاً ثبت شده و هنوز sealed نیست، انتخاب قبلی را نشان دهید و PUT تکراری لازم نیست. پس از Seal موفق مرحله ۱ تیک بخورد و `advance` با همان شناسه ادامه دهد. قبل از Seal کاربر می‌تواند انتخاب را تغییر دهد؛ بعد از آن نه. در 409 انتخاب/revision را refresh کنید.

**قدم ۲ | قرارداد اصلی**

- عنوان: «مطالعه و پذیرش قرارداد همکاری». در `master_issuance_pending`/`master_activation_pending`، پیام «در حال آماده‌سازی قرارداد» و وضعیت پیشرفت؛ از API ادمین یا PDF ساختگی استفاده نکنید. اگر Master مؤثر موجود است، Stepper قدم ۲ را تیک بزند و عبور خودکار کند؛ کاربر نباید دوباره رضایت بدهد.
- در `waiting_for=master_consent` یا `master_acceptance` و action مجاز، اطلاعات سند را نشان دهید؛ فقط با A-READ PDF واقعی (`GET /api/v1/merchant/agreements/{agreement_id}/document`) و تطابق SHA-256 مطابق §۷.۳. «مشاهده قرارداد»، امکان دانلود و checkbox بدون انتخاب اولیه «قرارداد را مطالعه کردم و می‌پذیرم». CTA «پذیرش و ادامه» فقط پس از دریافت و تطبیق سند و رضایت صریح کاربر مجاز. `POST /api/v1/merchant/master-agreements/{agreement_id}/accept` با شناسه نسخه/digest همان PDF و Key؛ سپس status و advance. رسید پذیرش به‌تنهایی تیک نیست؛ تا `master_effective` صبر کنید. اگر اختیار پذیرش ندارند، متن «پذیرش قرارداد باید توسط شخص مجاز انجام شود»؛ از نوشتن هدر هویتی یا دورزدن دسترسی خودداری کنید.

**قدم ۳ | انتخاب طرح و ابزار پذیرش**

- عنوان: «طرح‌های فروش اقساطی». در `acceptance_point_pending`/`eligibility_pending` پیام «در حال آماده‌سازی گزینه‌های فروش». `advance` کار binding و بررسی گزینه‌ها را انجام می‌دهد. در `waiting_for=plan_selection`، کارت هر عضو `available_plans`: کد طرح (در صورت وجود عنوان قابل فهم در طراحی موجود)، نوع اعتبار، سقف خرید و حداکثر مدت/ارز اعلام‌شده از سرور؛ هیچ مبلغ یا تعداد اقساط فرضی. ابزار پذیرش این مسیر «لینک پرداخت» است؛ POS/QR/شعبه را گزینه‌ای از این Wizard نسازید.
- در چند گزینه، checkbox هر طرح (بدون انتخاب اولیهٔ اجباری). CTA «تأیید طرح‌ها و ادامه» پس از انتخاب حداقل یک نسخهٔ مجاز. `POST /api/v1/merchant/onboarding/applications/{application_id}/financing-plans` با `financing_plan_version_ids` انتخاب‌شده و Key؛ پس از پاسخ، status و advance. اگر فقط یک طرح به‌صورت خودکار ثبت شد، آن را در خلاصه نشان داده و قدم را تیک بزنید، درخواست POST اضافی/صفحهٔ تأیید نمایشی نخواهید. اگر `waiting_for=no_eligible_plan` یا `POINT_NO_ELIGIBLE_PLAN`، متن «فعلاً طرح قابل ارائه برای این کانال وجود ندارد» و مسیر بازبینی؛ نه انتخاب مصنوعی و نه spin نامحدود. طرح‌های قبلاً انتخاب‌شده را فقط طبق grantهای جاری نمایش دهید؛ تغییر ضمنی یا افزودن خودکار ممنوع.

**قدم ۴ | پیوست شرایط تجاری**

- عنوان: «شرایط فروش و تسویه». برای هر طرح جاری، یک کارت مجزا با وضعیت «در حال آماده‌سازی»، «نیازمند پذیرش»، «پذیرفته‌شده / در حال نهایی‌سازی» یا «مؤثر». خلاصهٔ سقف، مدت، ارز، کمیسیون و برنامه تسویه از `terms_snapshot` دقیق همان Annex (§۷.۱)، نه محاسبهٔ تجاری در UI. پیشرفت داخل قدم مثلاً «۱ از ۲ پیوست پذیرفته شده» فقط از acknowledged/effective معتبر همان grantها، جدا از تیک کلی قدم.
- سند هر grant را با تطبیق `master_agreement_id`, `financing_plan_version_id`, `approval_revision` شناسایی کنید؛ برای هر سند PDF/digest و رضایت مستقل، `POST /api/v1/merchant/acceptance-point-annexes/{agreement_id}/accept` با Key خودش. بعد از هر تأیید status را بخوانید؛ advance می‌تواند تا توقف انسانی بعدی پیش برود. هنگام تغییر نسخه، رضایت محلی قبلی پاک شود. دکمهٔ «ادامه» پس از اتمام رضایت‌های لازم، نه پذیرش گروهی پنهانی. تیک مرحله تنها وقتی `annex_effective` همهٔ grantهای جاری در پاسخ سرور برقرار است.

**قدم ۵ | فعال‌سازی و دریافت لینک**

- عنوان: «آماده‌سازی فروش اقساطی». بعد از آخرین رضایت معتبر، Worker پایدار حتی پس از بسته شدن مرورگر Point را اعتبارسنجی/فعال می‌کند؛ `advance` همچنان راه Resume مجاز است (فرمان مستقل activate فقط طبق §۸). در حین بررسی، نمایش چهار وضعیت ساده: قراردادها، شرایط فروش، مقصد تسویه و ابزار فروش؛ اگر FC آماده نیست، پیام «آمادگی تسویه هنوز تأیید نشده؛ بعداً دوباره بررسی کنید» و CTA بررسی مجددِ مجاز، نه فرم شبا یا پیام موفقیت ساختگی.
- `can_issue_payment_link=true` + action `issue_payment_link` و مجوز L-MANAGE + `publication_ready_plans` معتبر: CTA «ساخت لینک پرداخت» برای Point منتخب. `POST /api/v1/merchant/payment-links` با Key و `acceptance_point_id` و `expected_activation_revision` واقعی (§۸). لینک برای همه طرح‌های قابل عرضهٔ همان Point مشترک است و خریدار در Checkout انتخاب می‌کند؛ انتشار خودکار/از طرف کاربر ممنوع. دریافت توکن فقط از پاسخ ساخت/Rotate؛ URL عمومی خریدار باید از تنظیمات واقعی Frontend باشد. CTA «کپی لینک» و «اشتراک‌گذاری» و «مدیریت لینک‌ها»، پس از refresh status و list با `acceptance_point_id`. هیچ لینک جعلی یا توکن از GET تولید نکنید.
- صفحه نتیجه: اگر `onboarding_complete=true`، Stepper همهٔ پنج قدم انجام‌شده و عنوان «فعال‌سازی تکمیل شده». کنار آن وضعیت عملیاتی جاری جدا نمایش داده شود: وقتی `purchase_available` و `new_commitment_allowed` برقرارند «آماده فروش اقساطی»؛ در غیر این صورت «فروش فعلاً در دسترس نیست» با دلیل قابل‌فهم. تکمیل تاریخی را با آمادگی مالی فعلی یکسان نگیرید. حتی وقتی یک لینک آماده است، CTA ساخت لینک دیگر فقط برای زوج‌های آمادهٔ فعلی. اگر همهٔ گزینه‌ها از نظر انتشار مسدودند، CTA حذف و مانع نمایش داده شود.
- پس از اتمام، کاربر به مدیریت کانال انتخابی و لینک‌ها هدایت شود (§۹)؛ جریان Merchant Onboarding تکرار نشود. «افزودن کانال دیگر» فقط به‌صورت درخواست صریح `start_new=true` بعد از sealed قبلی؛ Stepper بر اساس Draft جدید محاسبه شود، فعالیت کانال قبلی دست‌نخورده بماند. گزینهٔ «برگشت» مرور UI است، نه undo یا mutation قدم‌های تکمیل‌شده. API فهرست همه درخواست‌ها وجود ندارد؛ از لیست ساختگی محلی استفاده نکنید.

### ۲.۴. رفتار مشترک UI در تمام قدم‌ها

- نمایش حداقلی یک CTA اصلی و در صورت نیاز اقدام ثانویه «بعداً ادامه می‌دهم»/«بررسی مجدد». هنگام in-flight دوبار کلیک ممکن نباشد، ولی کل صفحه بی‌دلیل قفل نشود. عملیات نوشتنی با Key و intent ثابت طبق §۳؛ پیشرفت فقط بعد از تأیید سرور، نه optimistic update. هنگام پاسخ مبهم، وضعیت همان Draft refresh و در صورت نیاز همان فرمان بازپخش شود. اگر session/Workspace تغییر کرد درخواست/پاسخ قبلی را لغو یا بی‌اثر کنید.
- Loading/Empty/Error/Forbidden/Review/Rejected را برای هر قدم به‌صورت مستقل طراحی و تست کنید. خطای فنی خام (Stacktrace، اسم RPC، secret، URL داخلی) به پذیرنده نمایش داده نشود؛ متن فارسی قابل فهم + اقدام بعدی. در 401 «ورود دوباره»، در 403 «دسترسی لازم را ندارید»، 409 «اطلاعات تغییر کرده؛ وضعیت جدید را بررسی کنید»، 503/timeout «در حال حاضر امکان ادامه نیست؛ دوباره بررسی کنید» با شناسهٔ پیگیری در بخش جزئیات. متن دقیق و وضعیت از پاسخ معتبر، نه فقط HTTP. در نتیجه نامعلوم، ادعای شکست یا تکمیل نکنید.
- حالت انتظار خودکار: در زمان حضور کاربر در Wizard، یک `advance` در لحظه لازم و poll محدود GET status (Backoff مثال §۵)، سپس اقدام «بررسی مجدد». هنگامی‌که رضایت/انتخاب لازم است، review_required/rejected یا هیچ طرحی وجود ندارد، advance خودکار مکرر نزنید. به‌طور صریح حالت no_eligible_plan را از اختلال سرویس جدا کنید؛ unknown stage/action را fail-safe به وضعیت و refresh ببرید، نه ارسال فرمان جدید. تغییر صفحه یا logout، poll را متوقف کند.

### مسیر اجرایی (بدون فراخوانی API ادمین از مرورگر)

```mermaid
flowchart TD
    A["GET status"] --> B{"draft موجود؟"}
    B -->|نه| C["POST onboarding/draft"]
    B -->|بله| D["resume exact application_id"]
    C --> D
    D --> E["PUT channel; POST seal در صورت نیاز"]
    E --> F["POST applications/application_id/advance"]
    F --> G{"waiting_for"}
    G -->|master_consent| H["GET PDF; پذیرش Master"]
    H --> W["Worker پایدار؛ GET status برای مشاهده"]
    W --> G
    G -->|plan_selection| I["انتخاب از available_plans; POST plans"]
    I --> F
    G -->|annex_consent| K["GET PDF هر Annex; پذیرش مستقل"]
    K --> W
    G -->|complete| M["GET status; ساخت اختیاری لینک در صورت مجاز بودن"]
    M -->|در صورت درخواست صریح| N["POST payment-links"]
    N --> O["GET status; مدیریت لینک و readiness"]
    G -->|complete| O
    G -->|draft_submission| D
    G -->|no_eligible_plan یا review_required یا rejected| P["نمایش مانع / پیگیری"]
    F -->|خطا یا نتیجه نامعلوم| Q["GET status; retry کنترل‌شده"]
```

`GET status` صرفاً read/projection است و جای فرمان پیشبرد را نمی‌گیرد. پس از Seal یا انتخاب صریح طرح، `advance` را فراخوانی کنید. پس از پذیرش Master یا Annex، Worker پایدار ادامه را مستقل از مرورگر انجام می‌دهد؛ GET وضعیت را نشان می‌دهد و `advance` برای Resume مجاز باقی می‌ماند. این فرمان تا رسیدن به مانع/مرحلهٔ انسانی پیش می‌رود؛ رضایت یا انتشار لینک را به‌جای کاربر انجام نمی‌دهد. فراخوانی کور یا loop سریع ممنوع؛ پس از timeout ابتدا وضعیت همان draft را بازیابی کنید.

## ۳. قرارداد HTTP مشترک

Base URL از تنظیمات محیط و Gateway تأمین شود؛ همهٔ مسیرهای این سند عمومی و تحت `/api/v1` هستند. نام سرویس در URL اضافه نکنید. مسیر عمومی خریدار را با صفحهٔ مرورگر UI یکی فرض نکنید.

### هدرها

| هدر مرورگر | استفاده |
| --- | --- |
| `Authorization: Bearer <JWT>` | همهٔ APIهای پنل Merchant؛ JWT معتبر از Identity |
| `Accept: application/json` | تمام پاسخ‌های JSON |
| `Content-Type: application/json` | درخواست با JSON body |
| `Accept: application/pdf` | دریافت بایت PDF (خطا همچنان JSON است) |
| `Accept-Language: fa-IR` یا `en-US` | پیام‌های انسانی محلی؛ status/code/enum عوض نمی‌شوند |
| `Idempotency-Key: <UUID>` | یک کلید مستقل برای هر فرمان منطقی تغییر‌دهنده؛ کلید canonical UUID برای همهٔ فرمان‌های کلیددار توصیه می‌شود |
| `X-Request-Id`، `X-Trace-Id`، `X-Correlation-Id` | اختیاری؛ برای پیگیری خطا/پاسخ |

هدرهای مورد اعتماد سمت Gateway که فرانت **نباید خودش بسازد**: `x-auth-subject-id`، `x-auth-tenant-id`، `x-auth-context-id`، `x-auth-permissions`، `x-auth-merchant-id`، `x-auth-outlet-scope` و `x-auth-outlet-ids`. Workspace این مسیر باید `ALL_OUTLETS` با لیست Outlet خالی باشد؛ این معنی «داشتن شعبه» ندارد، بلکه دسترسی گسترده به Merchant است. هیچ‌گاه merchant ID موجود در Local Storage به عنوان اختیار قابل اعتماد ارسال نشود.

### Permissions

| نام کوتاه در جدول APIها | رشتهٔ دقیق |
| --- | --- |
| P-READ | `bnpl:merchant:participations:read:merchant` |
| P-SUBMIT | `bnpl:merchant:participations:submit:merchant` |
| A-READ | `bnpl:agreements:read:merchant` |
| A-ACCEPT | `bnpl:agreements:accept:merchant` |
| L-READ | `bnpl:merchantpaymentlinks:read:merchant` |
| L-MANAGE | `bnpl:merchantpaymentlinks:manage:merchant` |
| P-READ-ANY (ادمین) | `bnpl:merchant:participations:read:any` |
| P-MANAGE-ANY (ادمین) | `bnpl:merchant:participations:manage:any` |

فرانت حتی در محیط توسعه باید خطای دسترسی را مدیریت کند. وضعیت `next_actions` به‌تنهایی جای Permission نیست (مثلاً مشاهدهٔ سند با پذیرش سند صلاحیت متفاوت دارد). هیچ فراخوانی Merchant نباید با permission ادمین انجام شود.

### Envelope و خطا

نمونهٔ پاسخ کامل موفق (داده و شناسه‌ها نمونه‌اند، نه دادهٔ عملیاتی):

```json
{
  "data": {
    "id": "11111111-1111-4111-8111-111111111111",
    "revision": 1,
    "sealed": false
  },
  "meta": {
    "status": "success",
    "code": "MERCHANT_ONBOARDING_DRAFT_RETURNED",
    "message": "Onboarding draft returned.",
    "http_status_code": 200,
    "timestamp": "2026-12-29T08:00:00Z",
    "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
    "request_id": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
  }
}
```

`meta.correlation_id` و `meta.pagination` در صورت وجود اضافه می‌شوند. پیام نمونه ترجمه/متن تضمین‌شده نیست. سایر نمونه‌های این سند، مگر خلافش ذکر شود، فقط محتویات `data` هستند. GET فایل PDF استثنای envelope است.

```json
{
  "code": "VALIDATION_FAILED",
  "message": "Request validation failed.",
  "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
  "details": {
    "fields": ["sales_channel_id"],
    "violations": [
      {"code": "REQUIRED", "message": "Required.", "fields": ["sales_channel_id"]}
    ]
  }
}
```

`details` و `retry_after_seconds` درون details اختیاری‌اند. کد عمومی خطا با `blockers[].code` در status موفق متفاوت است. متن ترجمه‌شده را parse نکنید.

| HTTP | رفتار Frontend |
| --- | --- |
| 200 / 201 | نتیجهٔ فرمان را بپذیرید؛ سپس وضعیت دقیق draft را از سرور تازه کنید. |
| 400 / 422 | خطای ورودی یا پیش‌شرط؛ فیلد/کد را نمایش بدهید و بی‌جهت retry نکنید. |
| 401 | session معتبر نیست یا احراز هویت/هدر trusted ناقص است؛ به مسیر احراز هویت مراجعه کنید. |
| 403 | permission، Workspace یا اختیار پذیرش ناکافی؛ خودکار retry نکنید. |
| 404 | منبع ناموجود/خارج از دامنه یا خطای deployment/routing؛ به مسیر legacy fallback نکنید. |
| 409 | تعارض revision، پیش‌شرط، سند تغییرکرده، عملیات در جریان یا idempotency؛ ابتدا GET دقیق و سپس تصمیم. |
| 429 / 503، timeout یا 5xx | احتمال اختلال یا نتیجهٔ نامعلوم؛ backoff محدود، GET وضعیت، فقط در صورت نیاز همان فرمان با همان key و payload. خطا را شکست قطعی عملیات فرض نکنید. |

الگوی کلیدها: هنگام کلیک معتبر یک UUID بسازید، کلید و intent همان فرمان unresolved را برای retry منطقی نگه دارید، دکمه را در حین درخواست غیرفعال کنید. اگر پاسخ از دست رفت کلید جدید نسازید. پس از دریافت وضعیت و تصمیم جدید کاربر (مثلاً انتخاب کانال دیگر)، کلید جدید بسازید. کلید و intent در cache scoped به Merchant/session/draft و بدون ذخیرهٔ اطلاعات حساس نگهداری شود. هنگام خروج یا تغییر Workspace دادهٔ merchant قبلی نمایش داده نشود.

## ۴. فهرست APIهای مورد نیاز پنل

همهٔ مسیرها با Prefix مشترک `/api/v1` هستند و در Dev/Prod ثبت می‌شوند. در جدول، مسیر پس از Prefix آمده است. دستورات Point و قراردادها Workspace سراسری لازم دارند؛ مستندات ادمین در بخش ۱۰ است.

| Method | Path | Permission | Key | موفقیت |
| --- | --- | --- | --- | --- |
| GET | `/merchant/onboarding/status?application_id={application_id}` | P-READ | خیر | 200 |
| POST | `/merchant/onboarding/draft?start_new=true` | P-SUBMIT | بله | 200 |
| GET | `/merchant/onboarding/draft?application_id={application_id}` | P-SUBMIT | خیر | 200 |
| GET | `/merchant/onboarding/sales-channels` | P-READ | خیر | 200 |
| PUT | `/merchant/onboarding/draft/sales-channel` | P-SUBMIT | بله | 200 |
| POST | `/merchant/onboarding/draft/seal` | P-SUBMIT | بله | 200 |
| POST | `/merchant/onboarding/applications/{application_id}/advance` | P-READ + P-SUBMIT | خیر | 200 |
| POST | `/merchant/onboarding/applications/{application_id}/financing-plans` | P-READ + P-SUBMIT | بله | 200 |
| GET | `/merchant/master-agreements` | A-READ | خیر | 200 |
| GET | `/merchant/agreements` | A-READ | خیر | 200 |
| GET | `/merchant/agreements/{agreement_id}` | A-READ | خیر | 200 |
| GET | `/merchant/agreements/{agreement_id}/document` | A-READ | خیر | 200 PDF |
| POST | `/merchant/master-agreements/{agreement_id}/accept` | A-ACCEPT | بله | 200 |
| POST | `/merchant/acceptance-point-annexes/{agreement_id}/accept` | A-ACCEPT | بله | 200 |
| POST | `/merchant/acceptance-points/{acceptance_point_id}/activate` | P-SUBMIT | بله | 200 |
| POST | `/merchant/acceptance-points/{acceptance_point_id}/lifecycle` | P-SUBMIT | بله | 200 |
| POST | `/merchant/payment-links` | L-MANAGE | بله | 201 / replay 200 |
| GET | `/merchant/payment-links?acceptance_point_id={acceptance_point_id}` | L-READ | خیر | 200 |
| GET | `/merchant/payment-links/{payment_link_id}` | L-READ | خیر | 200 |
| POST | `/merchant/payment-links/{payment_link_id}/rotate` | L-MANAGE | بله | 201 / replay 200 |
| POST | `/merchant/payment-links/{payment_link_id}/revoke` | L-MANAGE | خیر | 200 |
| GET | `/merchant/payment-links/{payment_link_id}/history` | L-READ | خیر | 200 |

در queryهای GET مقدار `application_id` و `acceptance_point_id`، و در POST open مقدار `start_new` اختیاری‌اند. برای شروع اول query نداده و برای کانال بعدی به صورت صریح `start_new=true` بدهید.

## ۵. Status و بازیابی Wizard

### GET /api/v1/merchant/onboarding/status

- بدون body و Key؛ `application_id` اختیاری و UUID.
- وقتی شناسه داده نشده باشد: پیش‌نویس باز در اولویت، در غیر این صورت آخرین draft. با شناسه: همان درخواست متعلق به همین Merchant، وگرنه 404. به محض انتخاب Draft شناسه را برای refresh و resume در مسیر صفحه نگه دارید.
- GET به خودی خود تولید PDF، اعطای eligibility، فعال‌سازی یا صدور لینک انجام نمی‌دهد. می‌تواند شواهد تجاری/حقوقی و مقصد تسویهٔ Point منتخب را مشاهده/تازه کند. این مشاهده هیچ تضمین رزرو یا مجوز مالی نیست.
- کد موفق: `MERCHANT_ONBOARDING_STATUS_RETURNED`. پاسخ با `Cache-Control: private, no-store`.

نمونهٔ **کامل data** برای پذیرنده تازه (با مجوزهای لازم و بدون Draft):

```json
{
  "onboarding_complete": false,
  "current_stage": "open_draft",
  "completed_stages": [],
  "draft": null,
  "merchant_profile": null,
  "master_agreement": null,
  "acceptance_points": [],
  "readiness": {
    "commercial_terms": "unconfirmed",
    "commercial_publication_status": "unknown",
    "settlement_readiness": "unknown",
    "operational_ready": false
  },
  "blockers": [{"code": "ONBOARDING_DRAFT_REQUIRED"}],
  "next_actions": ["open_draft"],
  "agreement_documents_access": "available",
  "publication_ready_plans": [],
  "can_issue_payment_link": false,
  "can_issue_preview_payment_link": false,
  "purchase_available": false,
  "new_commitment_allowed": false
}
```

مدل‌های DTO اصلی برای استفاده در Frontend (UUID و تاریخ به شکل string؛ فیلدهای `?` اختیاری؛ آرایهٔ خالی را تحمل کنید):

```ts
type Draft = {
  id: string;
  revision: number;
  sales_channel_id?: string;
  sealed: boolean;
};

type WizardAgreement = {
  id: string;
  status: string;
  template_id: string;
  template_version: number;
  document_sha256?: string;
  acknowledged: boolean;
  effective: boolean;
  master_agreement_id?: string;
  financing_plan_version_id?: string;
  approval_revision?: number;
};

type WizardEligibility = {
  financing_plan_id: string;
  financing_plan_version_id: string;
  financing_plan_code: string;
  status: string;
  revision: number;
  current: boolean;
};

type WizardPoint = {
  id: string;
  sales_channel_id: string;
  status: string;
  lifecycle_revision: number;
  selected: boolean;
  financing_plan_eligibilities: WizardEligibility[];
  annexes: WizardAgreement[];
  ever_activated: boolean;
  onboarding_complete: boolean;
  payment_links: {
    prepared_count: number;
    published_count: number;
    usable_published_count: number;
    usable_published_plan_versions: string[];
  };
};

type WizardStatus = {
  application_review?: {
    revision: number;
    stage: string;
    status: "retryable" | "review_required" | "retry_approved" | "rejected" | "resolved";
    reason_code: string;
  };
  onboarding_complete: boolean;
  current_stage: string;
  completed_stages: string[];
  draft: Draft | null;
  merchant_profile: { id: string; status: string; commercial_status: string } | null;
  master_agreement: WizardAgreement | null;
  acceptance_points: WizardPoint[];
  readiness: {
    commercial_terms: "unconfirmed" | "snapshot_available";
    commercial_publication_status: "unknown" | "ready" | "blocked";
    settlement_readiness: "unknown" | "ready" | "not_configured" | "not_ready" | "destination_changed";
    settlement_observed_at?: string;
    operational_ready: boolean;
  };
  blockers: { code: string }[];
  next_actions: string[];
  agreement_documents_access: "available" | "restricted";
  publication_ready_plans: { financing_plan_id: string; financing_plan_version_id: string }[];
  can_issue_payment_link: boolean;
  can_issue_preview_payment_link: boolean;
  purchase_available: boolean;
  new_commitment_allowed: boolean;
};
```

شناسه‌های Point از `acceptance_points[].id` خوانده می‌شوند؛ تنها Point با `selected=true` مربوط به درخواست انتخاب‌شده است. یک Point دیگر را با index آرایه فعال نکنید. `master_agreement` و `annexes` فقط سند صادرشده و قابل نمایش را در اختیار کاربر مجاز می‌گذارند؛ با نبود مجوز خواندن، Master null و Annexes خالی می‌شود و `agreement_documents_access=restricted`.

### Stage و actionهای واقعی

| `current_stage` | action فعلی (در صورت مجاز بودن در `next_actions`) | نمایش / رفتار |
| --- | --- | --- |
| `open_draft` | `open_draft` | شروع فعال‌سازی |
| `select_sales_channel` | `select_sales_channel` | انتخاب کانال ثبت‌شده |
| `seal_draft` | `seal_draft` | تأیید و ارسال |
| `profile_pending` | — | بررسی آماده‌شدن پروفایل؛ اگر بعد از Seal باقی ماند پیگیری |
| `merchant_profile_blocked` | — | پذیرنده فعلاً واجد شرایط ادامه نیست؛ پیگیری |
| `master_issuance_pending` | — | advance برای آماده‌سازی PDF قرارداد اصلی |
| `master_acceptance` | `review_master_for_acceptance` | دریافت PDF Master؛ پذیرش فقط پس از رضایت صریح |
| `master_activation_pending` | — | advance برای مؤثرشدن قرارداد اصلی |
| `acceptance_point_pending` | — | advance برای binding Point |
| `acceptance_point_blocked` | — | Point در وضعیت مجاز ادامه نیست |
| `eligibility_pending` | — | advance برای offer طرح‌ها؛ در plan_selection انتخاب صریح |
| `annex_issuance_pending` | — | advance برای آماده‌سازی پیوست همهٔ طرح‌های منتخب |
| `annex_acceptance` | `review_annex_for_acceptance` | PDF و تأیید مستقل هر Annex موردنیاز |
| `annex_activation_pending` | — | advance برای مؤثرشدن پیوست‌ها |
| `point_activation_pending` | `activate_point` | advance یا فرمان مستقل با revision فعلی؛ FC ممکن است آماده نباشد |
| `onboarding_complete` | `issue_payment_link` در صورت نیاز و مجاز بودن | تکمیل تاریخی؛ مدیریت ابزار و readiness فعلی |

`completed_stages`: مقادیر موجود در کد عبارت‌اند از `draft_opened`، `sales_channel_selected`، `draft_sealed`، `profile_created`، `master_issued`، `master_acknowledged`، `master_effective`، `acceptance_point_bound`، `financing_eligibility_approved`، `annex_issued`، `annex_acknowledged`، `annex_effective`، `point_activated`، `payment_link_published`. این لیست را به مدل اجباری frontend تبدیل نکنید؛ stage/action ناشناخته باید به نمایش وضعیت و refresh امن منجر شود، نه ارسال command ناشناخته.

### Blockerها و انتظار

| کد یا گروه کد | متن/اقدام پیشنهادی UI |
| --- | --- |
| `ONBOARDING_DRAFT_REQUIRED`، `SALES_CHANNEL_SELECTION_REQUIRED`، `ONBOARDING_DRAFT_NOT_SEALED` | تکمیل فرم با action واقعی |
| `MERCHANT_PROFILE_REQUIRED`، `MERCHANT_PARTICIPATION_UNAVAILABLE` | در حال آماده‌سازی یا امکان ادامه فراهم نیست |
| `MASTER_AGREEMENT_ISSUANCE_REQUIRED`، `COMMERCIAL_ANNEX_ISSUANCE_REQUIRED` | در حال آماده‌سازی سند |
| `MASTER_AGREEMENT_ACCEPTANCE_REQUIRED`، `COMMERCIAL_ANNEX_ACCEPTANCE_REQUIRED` | مشاهده و پذیرش سند |
| `MASTER_AGREEMENT_EFFECTIVE_REQUIRED`، `COMMERCIAL_ANNEX_EFFECTIVE_REQUIRED` | در انتظار مؤثرشدن سند |
| `ACCEPTANCE_POINT_REQUIRED`، `POINT_FINANCING_ELIGIBILITY_REQUIRED` | در انتظار ایجاد Point / بررسی طرح |
| `ACCEPTANCE_POINT_LOCAL_PARTICIPATION_DENIED`، `MERCHANT_COMMERCIAL_STATUS_NOT_ACTIVE` | Point یا پذیرنده شرایط ادامه ندارد؛ پیگیری |
| `POINT_SETTLEMENT_READINESS_UNCONFIRMED`، `POINT_SETTLEMENT_NOT_READY`، `POINT_SETTLEMENT_PROVIDER_NOT_CONFIGURED`، `POINT_SETTLEMENT_DESTINATION_CHANGED` | آمادگی تسویه هنوز تأیید نشده؛ اطلاعات بانکی را در BNPL دوباره نگیرید |
| `SALES_CHANNEL_REFERENCE_UNCONFIRMED`، `POINT_TERMS_NOT_COVERED`، `POINT_PUBLICATION_READINESS_UNCONFIRMED` | شواهد کانال/تجاری آماده نیست؛ امکان انتشار قطعی نیست |
| `AGREEMENT_READ_PERMISSION_REQUIRED`، `POINT_ACTIVATION_PERMISSION_REQUIRED`، `PAYMENT_LINK_MANAGE_PERMISSION_REQUIRED` | نقش مجاز لازم است |
| `MERCHANT_SIGNING_AUTHORITY_REQUIRED` | پذیرنده حقوقی؛ اختیار امضای معتبر هنوز قابل اثبات نیست. وضعیت را نشان دهید و اجازه پذیرش ساختگی ندهید. |
| `ONBOARDING_APPLICATION_REVIEW_REQUIRED`، `ONBOARDING_APPLICATION_REJECTED` | ادامه خودکار متوقف؛ درخواست نیازمند بررسی یا رد شده |

در `application_review` فقط revision، stage، status و reason_code مشتری‌پسند ارائه می‌شود (نه یادداشت/هویت اپراتور). `review_required` و `rejected` مسدودکننده‌اند؛ `retryable` اختلال قابل تلاش مجدد است و `retry_approved` اجازهٔ بازآزمایی پیش‌شرط‌ها، نه تصویب تجاری؛ `resolved` یعنی مورد بررسی رفع شده است. `POINT_PLAN_SELECTION_REQUIRED` در `advance.onboarding_status.blockers` وقتی `waiting_for=plan_selection` تولید می‌شود؛ GET عادی الزاماً آن را یا کاتالوگ `available_plans` برنمی‌گرداند. برای بازیابی مرحلهٔ انتخاب پس از refresh، advance را برای draft دقیق فراخوانی کنید.

پیشنهاد UX: GET پس از فرمان و استفاده از onboarding_status نتیجهٔ advance؛ در انتظار فقط هنگام فعال‌بودن صفحه با backoff محدود poll وضعیت (مثلاً ۳ تا ۱۵ ثانیه، سپس دکمهٔ «بررسی مجدد»؛ توصیهٔ UI نه SLA). GET به تنهایی عملیات را پیش نمی‌برد. در retryable یا retry_approved با کنترل in-flight و backoff به همان advance برگردید؛ در نیازمند رضایت/انتخاب، review_required یا rejected، loop پیشبرد نزنید. تغییر Workspace/صفحه poll قبلی را لغو کند.

### جداسازی موفقیت تاریخی از آمادگی فعلی

- `onboarding_complete`: Point منتخب سابقهٔ فعال‌سازی دارد، مستقل از انتشار لینک، نه کل Merchant؛ حتی پس از ابطال/انقضای لینک یا قطعی موقت سرویس ممکن است true بماند.
- `ever_activated`: سابقهٔ Point؛ Status جاری جداست. وضعیت Point شامل `pending_readiness`، `active`، `suspended`، `terminated` است.
- `payment_links`: شمار ریشه‌های منطقی؛ نسخه‌های rotate دوباره شمرده نمی‌شوند. لینک داخلی آماده‌شده انتشار واقعی نیست.
- `publication_ready_plans`: زوج‌های دقیق طرح/نسخهٔ مجاز برای انتشار از Point منتخب؛ `payment_links.usable_published_plan_versions` نسخه‌های دارای لینک قابل استفاده از نظر lifecycle است. هر لینک به یک زوج دقیق تعلق دارد.
- `can_issue_payment_link`: قابلیت انتشار با مجوز و شواهد تجاری/حقوقی معتبر؛ به تنهایی آمادگی خرید یا FC را ثابت نمی‌کند. `can_issue_preview_payment_link` در مسیر فعلی false است.
- `purchase_available`، `new_commitment_allowed` و `readiness.operational_ready`: مشاهدهٔ فعلی از Point منتخب، لینک قابل استفاده و مقصد تسویهٔ دقیق فعلی؛ پیش‌شرط نهایی خرید و اعتبار خریدار در Backend مجدداً ارزیابی می‌شود.
- وضعیت `not_configured` یا `unknown` یا `destination_changed` خطای مالی قطعی یا ابطال Master نیست؛ وضعیت «آماده‌سازی/پیگیری» مستقل نشان دهید.

## ۶. APIهای ثبت و ادامهٔ درخواست

### ۶.۱. بازکردن درخواست — POST /api/v1/merchant/onboarding/draft

بدون JSON body، با `Idempotency-Key`. query `start_new` از نوع bool و اختیاری.

پاسخ 200:
```json
{"id":"11111111-1111-4111-8111-111111111111","revision":1,"sealed":false}
```

- بدون `start_new=true` همان Draft قابل بازیابی برمی‌گردد (حتی sealed).
- با `start_new=true` بعد از sealed قبلی، Draft جدید باز می‌شود؛ اگر Draft قابل ویرایش از قبل وجود داشته باشد همان برمی‌گردد. برای اضافه‌کردن کانال دوم از این query استفاده کنید، نه تغییر Draft sealed قبلی.
- هر request یک کانال؛ برای انتخاب چند کانال در UX، یک درخواست مستقل برای هر کانال بعد از Seal قبلی ایجاد کنید. ساخت چند Draft باز موازی مجاز نیست.
- با GET `/api/v1/merchant/onboarding/draft?application_id={id}` همان DTO خوانده می‌شود؛ explicit شناسهٔ بیگانه/ناموجود 404.

### ۶.۲. ثبت کانال — PUT /api/v1/merchant/onboarding/draft/sales-channel

```json
{"application_id":"11111111-1111-4111-8111-111111111111","expected_revision":1,"sales_channel_id":"social-channel-123"}
```

پاسخ 200:
```json
{"id":"11111111-1111-4111-8111-111111111111","revision":2,"sales_channel_id":"social-channel-123","sealed":false}
```

کانال را از پاسخ API خواندنی BNPL یعنی `GET /api/v1/merchant/onboarding/sales-channels` انتخاب کنید. BNPL از RPC رسمی `ListSalesChannels` استفاده می‌کند. این API به P-READ و Workspace سراسری نیاز دارد و merchant_id را از هویت معتبر دریافت می‌کند؛ پارامتر merchant_id یا Idempotency-Key لازم نیست. پارامترهای اختیاری `page_size` (پیش‌فرض ۵۰، حداکثر ۱۰۰) و `page_token` برای صفحه‌بندی هستند. `data.items` شامل `sales_channel_id`، `kind`، `status`، `display_name` (nullable)، `channel_version` و حسب نوع `platform_code` / `platform_label` (الزامی برای کانال اجتماعی) / `account_handle` یا `public_url` است. `platform_label` نام نمایشی ترجمه‌شده از کاتالوگ Merchant است (مثلاً «اینستاگرام» یا «بله» برای `Accept-Language: fa-IR`). BNPL همین هدر را برای RPCهای `ListSalesChannels` و `GetSalesChannel` به metadata با کلید `accept-language` منتقل می‌کند. در نبود هدر، Merchant زبان انگلیسی را انتخاب می‌کند؛ اگر نسخه قدیمی Merchant برچسب ندهد، BNPL خود `platform_code` را به‌عنوان label بازمی‌گرداند. کد پایدار `platform_code` و نام مستقل `display_name` را تغییر ندهید. `data.next_page_token` در صورت وجود صفحهٔ بعد و `data.observed_at` زمان مشاهده است. فقط کانال فعال قابل انتخاب است؛ اگر inactive/retired را نمایش می‌دهید، disabled باشند. صفحهٔ اول لزوماً تمام گزینه‌ها نیست؛ `next_page_token` را تا نبود آن دنبال کنید. لیست خالی ۲۰۰ با items خالی و نبود توکن ادامه است؛ خطای سرویس Merchant با لیست خالی جایگزین نمی‌شود. آدرس سایت، handle، platform، نوع یا وضعیت را به این بدنه اضافه نکنید. Backend تعلق، فعالیت و نسخهٔ مشاهده‌شده را اعتبارسنجی می‌کند.

نمونهٔ `data` از GET فهرست (شناسه/نام/زمان نمونه، نه داده واقعی):

```json
{
  "items": [
    {
      "sales_channel_id": "social-channel-123",
      "kind": "social_media",
      "status": "active",
      "display_name": "فروشگاه نمونه",
      "channel_version": 1,
      "platform_code": "instagram",
      "platform_label": "اینستاگرام",
      "account_handle": "sample_shop"
    }
  ],
  "next_page_token": "opaque-token",
  "observed_at": "2026-12-30T08:00:00Z"
}
```

برای صفحه بعد `page_token` را دقیقاً از `next_page_token` (با URL encoding) بسازید. نام قابل نمایش ممکن است null باشد؛ `kind` یکی از `social_media` و `website`، و `status` یکی از `active`، `inactive` و `retired` است. `public_url` فقط برای کانال وب‌سایت، فیلدهای اجتماعی فقط برای کانال اجتماعی؛ `next_page_token` در پایان ممکن است اصلاً وجود نداشته باشد. `400` توکن نامعتبر، `422` اندازه صفحه نامعتبر، `404` مرجع ناموجود و `503` اختلال مرجع یا پاسخ ناسازگار است. `observed_at` زمان مشاهدهٔ کانال‌هاست، نه تأیید آمادگی تجاری یا مالی.

### ۶.۳. Seal — POST /api/v1/merchant/onboarding/draft/seal

```json
{"application_id":"11111111-1111-4111-8111-111111111111","expected_revision":2}
```

پاسخ 200:
```json
{"id":"11111111-1111-4111-8111-111111111111","revision":2,"sales_channel_id":"social-channel-123","sealed":true}
```

مقدار revision را از پاسخ واقعی بگیرید، افزایش آن را حدس نزنید. Seal شواهد immutable ثبت اولیه (نوع حقیقی یا حقوقی معتبر، ثبت پایه کامل، وضعیت ACTIVE مرجع و کانال معتبر) را ذخیره می‌کند؛ در صورت نبود، پروفایل `pending_review` ایجاد می‌کند و پروفایل موجود را حفظ می‌کند. قرارداد، Point، صلاحیت طرح یا مجوز فروش صادر نمی‌کند. پس از Seal امکان تغییر کانال در همان Draft نیست. اگر اطلاعات مرجع تغییر کند، خطای واقعی را نمایش دهید و دوباره وضعیت/کانال را بخوانید؛ ثبت مجدد اطلاعات پایه در BNPL راه‌حل نیست.

پس از Seal موفق، `POST /api/v1/merchant/onboarding/applications/{application_id}/advance` را فراخوانی کنید. برای درخواست جدید، کانال جدید و `start_new=true`؛ Master معتبر مشترک می‌ماند. افزودن شعبه در آینده نباید به‌خودی‌خود Point قبلاً فعال را نامعتبر کند؛ وجود شعبه در زمان Seal یا افزودن آن بعد از Seal و Activation مانع اعتبار Point آنلاین نیست.

### ۶.۴. پیشبرد درخواست — POST /api/v1/merchant/onboarding/applications/{application_id}/advance

بدون body و بدون Idempotency-Key؛ به P-READ و P-SUBMIT و Workspace سراسری نیاز دارد. `application_id` همان UUID درخواست است، نه Point یا Merchant. سرور فرمان‌های داخلی را بر اساس وضعیت durable و هویت/نسخهٔ جاری تولید می‌کند. پاسخ 200، `data`:

```ts
type OnboardingPlanOption = {
  financing_plan_id: string;
  financing_plan_version_id: string;
  code: string;
  credit_kind: string;
  max_purchase_amount_minor: number;
  max_repayment_tenure_months: number;
  currency: string;
};
type AdvanceResult = {
  onboarding_status: WizardStatus;
  performed_stages: string[];
  waiting_for: string;
  available_plans: OnboardingPlanOption[];
};
```

`performed_stages` مراحل خودکاری است که همین فراخوانی انجام داده، نه همهٔ completed_stages تاریخی. `available_plans` فقط در مرحلهٔ eligibility از سرور خوانده می‌شود؛ null/خالی را نیز تحمل کنید. `onboarding_status` همان DTO بخش ۵ است. برای تصمیم UI ابتدا waiting_for و onboarding_status را با هم بررسی کنید:

| waiting_for | اقدام فرانت |
| --- | --- |
| `draft_submission` | تکمیل Draft یا Seal طبق وضعیت |
| `master_consent` | نمایش و پذیرش PDF Master؛ سپس advance |
| `plan_selection` | نمایش گزینه‌های available_plans، انتخاب صریح و POST plans؛ سپس advance |
| `no_eligible_plan` | پاسخ عادی 200 با مانع `POINT_NO_ELIGIBLE_PLAN`؛ بدون گزینهٔ ساختگی یا پیشبرد مکرر، وضعیت/پیگیری را نمایش دهید |
| `eligibility_approval` | اگر مشاهده شد، وضعیت/انتظار و بازخوانی امن؛ API ادمین از پنل Merchant ممنوع |
| `annex_consent` | نمایش و پذیرش همهٔ پیوست‌های لازم به‌صورت مستقل؛ سپس advance |
| `complete` | تکمیل تاریخی؛ readiness جاری را جداگانه نمایش دهید |
| `review_required` / `rejected` | وضعیت و مانع را نمایش دهید؛ پیشبرد مکرر خودکار نکنید |

خطاهای مراحل خودکار در پاسخ HTTP خطا گزارش می‌شوند و ممکن است outcome بازبینی ثبت شود. در خطا یا قطع ارتباط، GET همان draft، سپس تصمیم بر مبنای stage/review؛ advance را موازی نزنید. ناشناخته بودن waiting_for به معنی موفقیت نیست.

## ۷. طرح، شرایط تجاری و قرارداد PDF

### ۷.۱. انتخاب اولیهٔ طرح و نمایش شرایط

اگر فقط یک طرح واجد شرایط باشد، advance صلاحیت آن را خودکار ثبت می‌کند. اگر چند گزینه وجود داشته باشد، هیچ نسخه‌ای خودسرانه انتخاب نمی‌شود؛ از `available_plans` پاسخ advance یک یا چند نسخهٔ دقیق انتخاب کنید. گزینه‌ها بر اساس کاتالوگ فعال/منتشرشده/قابل درخواست و سیاست تجاری معتبر محدود شده‌اند. اگر هیچ گزینهٔ واجد شرایط نباشد، advance می‌تواند `waiting_for=no_eligible_plan` و `POINT_NO_ELIGIBLE_PLAN` را در پاسخ 200 بدهد. خطای dependency/سیاست و نبود گزینه را جدا نمایش دهید؛ نه سقف نامحدود یا طرح ساختگی.

`POST /api/v1/merchant/onboarding/applications/{application_id}/financing-plans` — P-READ + P-SUBMIT، Workspace سراسری، Idempotency-Key (UUID). درخواست:

```json
{
  "financing_plan_version_ids": [
    "11111111-1111-4111-8111-111111111111",
    "22222222-2222-4222-8222-222222222222"
  ]
}
```

آرایهٔ ۱ تا ۱۰۰ UUID یکتا از گزینه‌های دریافتی؛ نسخهٔ یک طرح را دوبار یا ID ثابت طرح را به جای نسخه نفرستید. پاسخ 200، `data`:

```ts
type PlanSelectionResult = {
  selected: {
    acceptance_point_id: string;
    financing_plan_version_id: string;
    purchase_channel: "payment_link";
    status: "approved" | "revoked";
    revision: number;
  }[];
  available: OnboardingPlanOption[];
};
```

فقط برای انتخاب اولیهٔ Point در pending_readiness، بعد از Seal، Master مؤثر و binding قابل استفاده است. انتخاب قبلی به‌صورت ضمنی توسعه، جایگزین یا پس از revoke احیا نمی‌شود؛ ارسال مجدد انتخاب دقیق یا replay طبق پیش‌شرط‌های سرویس. پس از موفقیت advance و وضعیت را تازه کنید؛ `selected` grant است نه سند مؤثر یا مجوز خرید. در Wizard فقط financing_plan_eligibilities با current=true و status=approved را grant جاری بدانید. کاتالوگ Outlet قدیمی جایگزین این API نیست.

مبلغ/مدت گزینه‌ها از سیاست پلتفرم می‌آیند؛ پذیرنده در body مبلغ، مدت، ارز، کمیسیون یا تسویه تعیین نمی‌کند. شرایط حقوقی نهایی از PDF و snapshot Annex دقیق همان plan خوانده می‌شوند. `GET /api/v1/merchant/agreements/{agreement_id}` با A-READ، `data.agreement` و `data.acceptances` می‌دهد. در `agreement.terms_snapshot` مربوط به Annex، `schema`، `currency` و `merchant_terms[]` قرار دارند. در سطر دقیق:
- `plan_id`، `plan_version_id`، `plan_version`، `plan_code`
- `installment_count`، `initial_payment_required`، `repayment_schedule`، `purchase_channel`
- `commission_at_issue_bps`، `commission_min_bps`، `commission_max_bps`؛ (۱۰۰ BPS = ۱ درصد)
- `commission_policy` و `settlement_policy` با id/version
- `settlement_schedule[]` شامل `month_offset`، `day_of_month`، `share_bps`؛ زمان‌بندی نسبی قرارداد، نه تاریخ تسویهٔ خرید واقعی
- `point_purchase_limits` (برای Annex مسیر Point): `currency`، `max_purchase_amount_minor`، `max_repayment_tenure_months`، `enable_installments`، `enable_monthly`، `provisioning_policy` (id/version).

ارز، سقف و محصولات مجاز از سیاست Merchant Provisioning معتبر در Annex همان Point/طرح تثبیت می‌شوند؛ روی کل Merchant اعمال نمی‌شوند. در checkout مسیر Point، ارز از Annex پذیرفته‌شده و معتبر و محدودیت‌ها از اشتراک شرایط پذیرفته‌شده و سیاست جاری کنترل می‌شوند؛ کنترل‌های اعتبار، دسترسی و مبلغ تغییر نکرده‌اند. Master و قراردادهای دیگر snapshot متفاوت دارند. نمایش خلاصهٔ تجاری جایگزین PDF نیست.

### ۷.۲. تولید PDF در بک‌اند (Gotenberg)

در کد فرآیند واقعی:
1. انتخاب template فعال و نسخهٔ منتشرشده، رزرو سند برای scope دقیق و snapshot اطلاعات حقوقی/تجاری.
2. رندر HTML قرارداد به PDF با renderer پیکربندی‌شدهٔ Gotenberg خارج از تراکنش DB؛ بررسی کامل‌بودن بایت‌ها و محاسبه SHA-256.
3. ذخیرهٔ خصوصی immutable artifact و ثبت digest؛ در صورت بازیابی یک artifact قبلی معتبر، همان بایت‌ها استفاده می‌شوند، نه قرارداد جدید.
4. سند در `pending_acceptance` برای طرف قرارداد قابل مشاهده می‌شود. در صورت نبود سند/خطای renderer، رضایت را باز نکنید.

مسیر داخلی `EnsureOnboardingMaster` و `EnsureOnboardingAnnex` این عملیات را از orchestration انجام می‌دهند. این عملیات با فراخوانی HTTP advance در بک‌اند انجام می‌شود؛ فرانت API مستقیم تولید PDF فراخوانی نمی‌کند. صدور دستی مجاز از مسیر ادمین نیز امکان‌پذیر است (فقط جهت شناخت رفتار بک‌اند، **پنل پذیرنده این‌ها را فراخوانی نمی‌کند**):
- `POST /api/v1/admin/master-agreements/issue`
- `POST /api/v1/admin/acceptance-point-annexes` (رزرو)
- `POST /api/v1/admin/acceptance-point-annexes/{agreement_id}/issue` (صدور PDF)

Generic generate/preview template مسیر جایگزین رضایت Master یا Annex Wizard نیست. Gotenberg، storage و template code نباید مستقیماً از browser تنظیم یا فراخوانی شوند.

### ۷.۳. خواندن متادیتا و PDF

- Master جاری: `status.master_agreement`؛ در صورت نیاز `GET /api/v1/merchant/master-agreements` (آرایهٔ موارد صادرشده با id، template_id، template_version، document_sha256، status و document_path).
- Annex جاری: `status.acceptance_points.find(p => p.selected).annexes`؛ سندی که master_agreement_id آن منطبق بر Master جاری و financing_plan_version_id و approval_revision آن منطبق با grant فعلی approved/current باشد. فقط سند `pending_acceptance` با digest و `acknowledged=false` را برای پذیرش جدید ارائه کنید. در صورت انتخاب چند طرح، همهٔ Annexهای مطابق grantهای جاری را جداگانه ارائه و برای هرکدام رضایت مستقل ثبت کنید؛ به یک سند یا اولین عضو آرایه اکتفا نکنید. اگر برای یک grant چند سند مبهم وجود دارد، انتخاب دلخواه نکنید و پیگیری کنید.
- فهرست و جزئیات عمومی سند: `GET /api/v1/merchant/agreements` (آرایه در data، فیلتر اختیاری `status`) و `GET /api/v1/merchant/agreements/{agreement_id}`؛ از وضعیت Wizard برای هدایت پذیرش استفاده کنید، نه لیست قراردادهای قدیمی.

**دریافت بایت دقیق فایل:**
```http
GET /api/v1/merchant/agreements/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa/document
Authorization: Bearer <JWT>
Accept: application/pdf
```

پاسخ موفق:
```http
HTTP/1.1 200 OK
Content-Type: application/pdf
Content-Disposition: attachment; filename="agreement-aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa.pdf"
Cache-Control: no-store
X-Content-Type-Options: nosniff
X-Document-Sha256: <64 hexadecimal characters>
```

Body بایت‌های PDF ذخیره‌شده است، نه JSON، base64، download URL یا HTML. برای مرورگر، fetch با Bearer انجام بدهید، status و نوع محتوا را بررسی کنید، blob را داخل PDF viewer یا object URL محلی نمایش دهید و URL را هنگام خروج revoke کنید. لینک عمومی یا URL دائمی storage وجود ندارد. اگر خطای JSON برگشت، آن را parse کنید، نه PDF.

Digest مورد انتظار را از متادیتا/Status همان سند بگیرید و روی بایت‌های دقیق دریافت‌شده نیز SHA-256 حساب کنید (در HTTPS/secure context با Web Crypto) و تطبیق دهید. در mismatch پذیرش را مسدود و status/PDF جاری را مجدداً بگیرید. هدر `X-Document-Sha256` اگر در same-origin/پیکربندی مجاز CORS قابل خواندن است نیز باید تطبیق داشته باشد. در Envoy هر دو محیط در snapshot فعلی این هدر و Content-Disposition در `expose_headers` نیستند؛ در cross-origin به readable بودن آن‌ها تکیه نکنید. نام فایل محلی را از ID و digest را از DTO بگیرید؛ اگر محاسبهٔ digest ممکن نیست، پذیرش بدون تأیید را به fallback ناامن تبدیل نکنید و با تیم زیرساخت هماهنگ کنید.

نمونهٔ منطق پیشنهادی viewer (نه API جدید):
```ts
async function getReviewedPdf(base: string, token: string, doc: WizardAgreement) {
  if (!doc.document_sha256) throw new Error("Missing document digest");
  const res = await fetch(
    base + "/api/v1/merchant/agreements/" + encodeURIComponent(doc.id) + "/document",
    { headers: { Authorization: "Bearer " + token, Accept: "application/pdf" },
      cache: "no-store" }
  );
  if (!res.ok) throw await res.json().catch(() => new Error("Document unavailable"));
  if (!res.headers.get("content-type")?.startsWith("application/pdf"))
    throw new Error("Unexpected content type");
  const bytes = await res.arrayBuffer();
  const sha = Array.from(new Uint8Array(await crypto.subtle.digest("SHA-256", bytes)),
    b => b.toString(16).padStart(2, "0")).join("");
  const header = res.headers.get("X-Document-Sha256");
  if (sha !== doc.document_sha256 || (header && header !== sha))
    throw new Error("Document changed");
  return { blob: new Blob([bytes], {type: "application/pdf"}), sha };
}
```

اطلاعات قرارداد، بایت PDF و digest به همراه اطلاعات هویتی را analytics/log یا cache سراسری نفرستید. نمایش snapshot برای مطالعهٔ کاربر است؛ قبلاً دیدن سند دیگری یا کلیک «ادامه» رضایت به سند فعلی محسوب نمی‌شود.

### ۷.۴. پذیرش سند با رضایت صریح

برای Master: `POST /api/v1/merchant/master-agreements/{agreement_id}/accept`

برای Annex: `POST /api/v1/merchant/acceptance-point-annexes/{agreement_id}/accept`

هر دو A-ACCEPT، Workspace سراسری و `Idempotency-Key` لازم دارند. بدنه دقیق و مشترک:

```json
{
  "accepted": true,
  "template_id": "33333333-3333-4333-8333-333333333333",
  "template_version": 1,
  "document_sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
}
```

مقادیر بالا نمونه‌اند؛ ID/نسخه/digest واقعی باید دقیقاً از سند بررسی‌شده بیایند. `accepted: true` فقط در اثر اقدام صریح کاربر پس از نمایش موفق سند؛ پیش‌فرض checkbox false. سمت سرور اختیار شخص حقیقی طرف قرارداد و تطبیق سند بررسی می‌شود. پذیرنده حقوقی می‌تواند درخواست ثبت کند و اطلاعات سند از مرجع حقوقی معتبر خوانده می‌شود؛ تا ارائه قرارداد معتبر اختیار امضای نماینده، سرور پذیرش شرکت را مجاز نمی‌کند؛ A-ACCEPT به‌تنهایی اثبات signer بودن نیست. Generic `/merchant/agreements/{agreement_id}/accept` را برای این دو نوع جایگزین نکنید.

پاسخ 200، `meta.code=AGREEMENT_ACCEPTED`:
```json
{
  "command_id":"55555555-5555-4555-8555-555555555555",
  "agreement_id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
  "template_id":"33333333-3333-4333-8333-333333333333",
  "template_version":1,
  "document_sha256":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
  "acknowledged_at":"2026-12-29T08:30:00Z"
}
```

این رسیدِ acknowledgment است؛ توافق‌نامه الزاماً هنوز active/effective نیست. همان فرمان idempotent است. پس از موفقیت GET status را با application_id تکرار کنید و advance را برای مؤثرشدن سند و ادامهٔ مراحل صدا بزنید. اگر چند Annex منتظر پذیرش‌اند، تک‌تک را با رضایت مستقل تکمیل کنید. در صورت رد یا انصراف، POST نزنید؛ مسیر decline جداگانه در این API تعریف نشده است. هنگام تغییر سند، تأیید قبلی UI را پاک و PDF جدید را ارائه کنید.

## ۸. فعال‌سازی Point و صدور لینک

### فعال‌سازی — POST /api/v1/merchant/acceptance-points/{acceptance_point_id}/activate

در مسیر استاندارد Wizard، advance پس از مؤثرشدن همهٔ پیوست‌ها Point را فعال می‌کند؛ فرمان مستقل زیر برای کنترل صریح/بازیابی باقی است. فقط وقتی `next_actions` شامل `activate_point` و Point منتخب درست است و P-SUBMIT دارید. Key و body:

```json
{"expected_revision":0}
```

`expected_revision` همان `acceptance_points[].lifecycle_revision` از status جاری است (صفر در شروع می‌تواند معتبر باشد؛ همیشه صفر نفرستید). پاسخ 200:
```json
{"acceptance_point_id":"44444444-4444-4444-8444-444444444444","status":"active","revision":1}
```

فعال‌سازی مستقل Point، Master مؤثر و Annex مؤثر هر grant منتخب، policy مناسب، تعلق و پیوستگی کانال و readiness مقصد FC را دوباره بررسی می‌کند. خواندن مقصد تسویه در این مرحله ثبت Entitlement، ساخت Position، پرداخت یا برداشت نیست. پس از فرمان از GET status استفاده کنید. در اختلال FC روی `pending_readiness` بمانید و retry مجاز را دنبال کنید؛ هیچ mock مالی در frontend نسازید.

### صدور لینک — POST /api/v1/merchant/payment-links

فقط با L-MANAGE و `can_issue_payment_link=true` برای Point درست (در جریان Wizard، اولین انتشار با `issue_payment_link` در next_actions). برای ساخت لینک اضافی در صفحه مدیریت، capability جاری را دوباره بررسی کنید، حتی اگر Wizard تکمیل تاریخی باشد. Key لازم است؛ body:
```json
{
  "acceptance_point_id":"44444444-4444-4444-8444-444444444444",
  "expected_activation_revision":1
}
```

مقدار revision آخرین lifecycle_revision فعال است. لینک مختص Point و مشترک میان طرح‌های قابل عرضه است؛ financing_plan_id و financing_plan_version_id را در صدور لینک نفرستید. خریدار نسخهٔ طرح را در Checkout انتخاب می‌کند.  `external_outlet_id` را نفرستید. body شامل مبلغ، ارز یا تعداد اقساط نیست؛ این لینک ابزار پذیرش است، نه مبلغ یک خرید.

نمونهٔ پاسخ 201 (تکرار همان command با `replayed=true`، 200):
```json
{
  "preview_only":false,
  "acceptance_point_id":"44444444-4444-4444-8444-444444444444",
  "activation_revision":1,
  "id":"77777777-7777-4777-8777-777777777777",
  "root_payment_link_id":"77777777-7777-4777-8777-777777777777",
  "external_merchant_id":"88888888-8888-4888-8888-888888888888",
  "purchase_channel":"payment_link",
  "version":1,
  "status":"active",
  "payment_link_token":"mpl_example",
  "valid_from":"2026-12-29T08:40:00Z",
  "token_replayable_until":"2026-12-30T08:40:00Z",
  "replayed":false
}
```

`token_replayable_until` مهلت تحویل مجدد توکن با همان Key است، نه تاریخ انقضای لینک. تاریخ‌های بالا صرفاً نمونه هستند. کد موفق `MERCHANT_PAYMENT_LINK_CREATED`. پاسخ no-store است. توکن صرفاً در پاسخ صدور/Rotate ارائه می‌شود؛ در GETها قابل بازخوانی نیست. آن را برای کپی/اشتراک‌گذاری توسط کاربر با مسیر **صفحهٔ عمومی خریدار که فرانت مالک آن است** و تنظیمات محیط ترکیب کنید؛ مسیر API Resolve به‌خودی خود صفحهٔ پرداخت HTML نیست. URL عمومی ثابت اختراع نکنید. توکن خام را به log/analytics یا Local Storage دائمی نفرستید؛ اگر تحویل گم شد، در بازهٔ مجاز همان Key/بدنه را بازیابی، در غیر این صورت طبق چرخهٔ rotate مدیریت کنید.

بعد از صدور، status و لیست لینک را تازه کنید. `preview_only=false` تضمین آمادگی جاری فروش نیست؛ بخش ۵ را برای نمایش اعمال کنید.

## ۹. مدیریت لینک پرداخت پس از فعال‌سازی

مسیرهای موجود Outlet تغییر نکرده‌اند. نوع لینک از وضعیت ذخیره‌شدهٔ سرور خوانده می‌شود. لینک Point فقط با Workspace سراسری دیده و مدیریت می‌شود. فهرست خالی `200` با `data: []` است.

توکن خام، هش توکن و دادهٔ مالی داخلی در فهرست، مشاهده و تاریخچه برنمی‌گردد.

### فهرست

`GET /api/v1/merchant/payment-links`

- مجوز خواندن: `bnpl:merchantpaymentlinks:read:merchant`
- Query اختیاری: `acceptance_point_id`
- فیلتر `acceptance_point_id` فقط با Workspace سراسری مجاز است.

نمونهٔ آیتم Point:

```json
{
  "id": "7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b",
  "root_payment_link_id": "7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b",
  "external_merchant_id": "8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c",
  "acceptance_point_id": "44444444-4444-4444-8444-444444444444",
  "activation_revision": 1,
  "financing_plan_id": "66666666-6666-4666-8666-666666666666",
  "financing_plan_version_id": "11111111-1111-4111-8111-111111111111",
  "preview_only": false,
  "purchase_channel": "payment_link",
  "version": 1,
  "status": "active",
  "lifecycle_usable": true,
  "valid_from": "2026-08-09T12:00:00Z",
  "created_at": "2026-08-09T12:00:00Z",
  "updated_at": "2026-08-09T12:00:00Z"
}
```

اقدام پیشنهادی: لینک Point منتشرشده را با وضعیت چرخهٔ واقعی آن نشان دهید. `preview_only=false` نوع انتشار است و `lifecycle_usable=true` مجوز مالی خرید نیست.

### مشاهده

`GET /api/v1/merchant/payment-links/{payment_link_id}`

همان شکل آیتم فهرست را مستقیماً در `data` برمی‌گرداند. دسترسی پذیرندهٔ دیگر یا لینک خارج از دامنه نباید جزئیات لینک را نشان دهد.

### ابطال

`POST /api/v1/merchant/payment-links/{payment_link_id}/revoke`

- مجوز مدیریت
- بدون بدنه
- تکرار ابطال همان `root_payment_link_id`، `revoked_payment_link_ids` و `revoked_at` قبلی را برمی‌گرداند.

```json
{
  "root_payment_link_id": "7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b",
  "revoked_payment_link_ids": ["7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b"],
  "revoked_at": "2026-08-09T12:00:00Z"
}
```

پس از ابطال، خرید تازه از آن لینک شروع نمی‌شود. Checkoutهای Resolveشده ولی هنوز تأییدنشده نباید به تعهد مالی جدید برسند. اگر تأیید مالی قبلاً شروع شده باشد، بازیابی همان عملیات حفظ می‌شود. تاریخچه بعد از ابطال و تعلیق Point قابل خواندن است؛ نمایش تاریخچه مجوز خرید جدید نیست.

### چرخش

`POST /api/v1/merchant/payment-links/{payment_link_id}/rotate`

- مجوز مدیریت
- `Idempotency-Key` الزامی
- بدنه اختیاری: `{"grace_period_seconds": 3600}`

چرخش توکن جدید می‌سازد، به همان Point، همان زوج طرح/نسخه و همان `activation_revision` می‌ماند، و سیاست تجاری/حقوقی/کانال/نسخهٔ فعال را دوباره بررسی می‌کند. لینک به Point یا مقصد دیگر منتقل نمی‌شود. `preview_only` حفظ می‌شود. تکرار همان کلید تا پایان پنجرهٔ تحویل همان توکن را برمی‌گرداند.

پاسخ موفق چرخش اول معمولاً `201` است؛ بازپخش همان کلید `200` با `replayed=true`. اگر Point تعلیق شده یا revision فعال عوض شده باشد، چرخش رد می‌شود.

بدنه بدون grace_period_seconds از default پیکربندی استفاده می‌کند و مقدار بیش از MaxGrace پیکربندی رد می‌شود. کلیدهای لینک از نظر backend رشتهٔ غیرخالی با حداکثر ۱۲۸ کاراکتر هستند؛ UUID canonical توصیهٔ یکپارچهٔ فرانت است. مهلت چرخش همان سیاست مشترک لینک Outlet است. وقتی `grace_period_seconds` مثبت است، توکن قبلی تا پیش از `valid_until` در وضعیت `retiring` می‌ماند و برای Resolve و شروع Checkout معتبر قابل استفاده است. در لحظهٔ `valid_until` توکن قبلی دیگر قابل استفاده نیست. `grace_period_seconds: 0` توکن قبلی را بلافاصله از اعتبار خارج می‌کند. ابطال لینک در همین مهلت، توکن قبلی و توکن تازه را هر دو از Resolve عمومی خارج می‌کند. ادامهٔ Checkout از قبل ساخته‌شده با توکن تاریخی نشست انجام می‌شود.

### تاریخچه

`GET /api/v1/merchant/payment-links/{payment_link_id}/history`

نسخه‌ها و وضعیت‌های چرخه را به‌صورت آرایه در `data` برمی‌گرداند. بعد از تعلیق Point هم برای مالک مجاز قابل خواندن است. توکن خام ندارد.

### چرخهٔ عمر Point (مستقل از ابطال لینک)

`POST /api/v1/merchant/acceptance-points/{acceptance_point_id}/lifecycle` — P-SUBMIT، Workspace سراسری، Idempotency-Key UUID. بدنه:

```json
{
  "expected_revision": 1,
  "status": "suspended",
  "reason": "توقف موقت فروش اقساطی"
}
```

`expected_revision` از lifecycle_revision جاری، حداقل صفر؛ reason الزامی و حداکثر ۵۰۰ کاراکتر. وضعیت درخواست فقط یکی از suspended، pending_readiness، terminated است. انتقال‌های مجاز:

| وضعیت مبدأ | مقصد مجاز |
| --- | --- |
| pending_readiness | terminated (تعلیق تنها پس از حداقل یک فعال‌سازی معتبر) |
| active | suspended / terminated |
| suspended | pending_readiness / terminated؛ در Hold ادمین فقط Review مصوب رفع محدودیت می‌کند |
| terminated | هیچ (پایانی) |

پاسخ 200:

```ts
type PointLifecycleResult = {
  acceptance_point_id: string;
  external_merchant_id: string;
  revision: number;
  previous_status: string;
  status: string;
  actor_subject_id: string;
  tenant_id: string;
  context_id: string;
  actor_type: "merchant" | "admin";
  reason: string;
  decision_id: string;
  occurred_at: string;
};
```

پس از پاسخ یا conflict، status همان draft و فهرست لینک را تازه کنید. بازگشت از تعلیق فقط به pending_readiness است و به معنی فعال‌شدن نیست؛ advance یا فرمان activate باید قراردادها، grantها، policy و FC را دوباره اعتبارسنجی کند. ادمین ممکن است hold مستقل داشته باشد؛ فرانت حق دورزدن آن را ندارد. لینک‌های revision قبلی پس از reactivation دوباره قابل استفاده نمی‌شوند؛ لینک جدید با revision فعال و طرح مجاز منتشر کنید. پایان یا تعلیق Point، خریدهای قبلی/تعهدات مالی شناخته‌شده را لغو نمی‌کند و Point دیگر را تغییر نمی‌دهد. تأیید واضح کاربر خصوصاً برای termination ضروری است.

### تعلیق اداری و درخواست بررسی مجدد

تعلیق اداری بر زوج ثابت پذیرنده و Sales Channel اعمال می‌شود و با تغییر نسخهٔ مقصد، Draft تازه یا ساخت Point جدید دور زده نمی‌شود. کانال‌های مستقل دیگر تحت همان Merchant بدون دلیل مسدود نمی‌شوند. پذیرنده‌ای که هنوز هرگز Point فعال نداشته، از مسیر بررسی درخواست اولیه استفاده می‌کند، نه تعلیق فعالیت.

- `GET /api/v1/merchant/acceptance-points/{acceptance_point_id}/lifecycle` با P-READ و workspace کامل: وضعیت جاری، `ever_activated`، `administratively_suspended`، `can_request_suspension_review`، `suspension` (آخرین/منتخب)، `suspensions` (نسل‌های تعلیق)، `history` و `suspension_reviews`. پارامترهای اختیاری `suspension_decision_id`، `before_generation`، `before_revision`، زوج `before_requested_at` / `before_id` و `limit`. cursorهای خروجی همین نام‌ها با پیشوند next هستند. اطلاعات داخلی Admin در پاسخ پذیرنده وجود ندارد. اگر Hold از Point دیگری در همان کانال منشأ گرفته، کاربر به `suspension.acceptance_point_id` برای درخواست بررسی همان محدودیت هدایت شود.
- `POST /api/v1/merchant/acceptance-points/{acceptance_point_id}/suspension-reviews` با P-SUBMIT و Idempotency-Key UUID. بدنه:
  ```json
  {"suspension_decision_id":"<Decision UUID>","explanation":"علت درخواست بررسی مجدد"}
  ```
  یک درخواست باز برای هر نسل؛ پاسخ وضعیت pending، approved یا rejected/نتیجهٔ ثبت اصلی در replay. کلید یکسان تنها همان عمل را بازپخش می‌کند؛ تغییر payload یا درخواست تازه در زمان وجود درخواست باز Conflict است.
- در Wizard، `administratively_suspended` و `channel_activation_stale` به‌ترتیب Hold جاری و نیاز به بررسی فعال‌سازی پس از تغییر نسل کانال را نشان می‌دهند. کدهای blocker: `POINT_CHANNEL_ADMINISTRATIVELY_SUSPENDED` و `POINT_CHANNEL_REACTIVATION_REQUIRED`. Stepper مراحل انجام‌شده را حفظ کند، ولی درخواست خرید و صدور/چرخش جدید در حالت مسدود فعال نباشد.

پنل Admin: `GET /api/v1/admin/merchant/acceptance-point-suspension-reviews` با P-READ-ANY، فیلترهای اختیاری `external_merchant_id`، `acceptance_point_id`، `sales_channel_id`، `review_id` و `status=pending|approved|rejected`؛ pagination استاندارد `limit`، `after_id`، `after_created_at` (زمان ثبت درخواست) و `order`؛ زوج cursor بعدی از `meta.pagination.keyset` خوانده شود. با review_id جزئیات دقیق همان درخواست را بخوانید. `GET /api/v1/admin/merchant/acceptance-points/{acceptance_point_id}/lifecycle?external_merchant_id=...` مرجع تاریخچه و یادداشت داخلی است.

فرمان `POST /api/v1/admin/merchant/acceptance-points/{acceptance_point_id}/suspension-reviews/{review_id}/decision` با P-MANAGE-ANY و Idempotency-Key UUID؛ ورودی:
```json
{
  "external_merchant_id": "<Merchant UUID>",
  "suspension_decision_id": "<Decision UUID>",
  "expected_revision": 5,
  "resolution": "approved",
  "public_reason": "رفع علت محدودیت تأیید شد",
  "internal_note": "یادداشت غیرعمومی اختیاری"
}
```
رد با `resolution=rejected` Hold را حفظ می‌کند؛ تأیید فقط همان نسل را آزاد می‌کند. تصمیم Admin مجوز فعال‌سازی مستقیم نیست؛ Worker یا Advance همان Point را با شرایط فعلی بررسی می‌کند. پس از فعال‌سازی واقعی باید لینک مناسب revision جدید منتشر شود. وضعیت نهایی و دلیل مسدود بودن را از Wizard/GET مجدد بگیرید. هیچ لینک قدیمی به‌صورت خودکار احیا نمی‌شود. عملیات مالی که قبلاً وارد Journal/مرز dispatch معتبر شده‌اند تعیین تکلیف می‌شوند و تعلیق، آنها را خودکار لغو نمی‌کند.

### پیوست فنی: Checkout خریدار با لینک منتشرشده

این قسمت مرز خروج از Wizard و شروع خرید است، نه فرایند پنل Merchant. Resolve اولیه عمومی است؛ ساخت و ادامهٔ Checkout خریدار به JWT و مجوزهای مربوطه نیاز دارد.

1. `GET /api/v1/payment-links/{payment_link_token}` لینک منتشرشده را Resolve می‌کند. پاسخ Point دارای `preview_only: false` است و `external_outlet_id` ندارد. توکن فعال و توکن در مهلت چرخش، تا پیش از `valid_until`، هر دو Resolve می‌شوند.
2. `POST /api/v1/payment-links/{payment_link_token}/checkout-sessions` با مبلغ، ارز و `Idempotency-Key` نشست می‌سازد. ساخت نشست جدید فقط با توکنی انجام می‌شود که در همان لحظه قابل استفاده باشد.
3. `GET /api/v1/payment-links/{payment_link_token}/checkout-sessions/{checkout_session_token}` وضعیت، گزینه‌های اعتبار و پیشنهاد را می‌خواند.
4. `PUT /api/v1/payment-links/{payment_link_token}/checkout-sessions/{checkout_session_token}/selection` پیشنهاد/نوع اعتبار مجاز را طبق پاسخ checkout انتخاب می‌کند؛ در Point طرح و نسخه از لینک ثابت شده‌اند و خریدار نمی‌تواند طرح دیگری جایگزین کند.
5. `POST /api/v1/payment-links/{payment_link_token}/checkout-sessions/{checkout_session_token}/confirm` تأیید است.

پس از ساخت نشست، ادامه با توکن نشست هم ممکن است:

- `GET /api/v1/payment-links/checkout-sessions/{checkout_session_token}`
- `PUT /api/v1/payment-links/checkout-sessions/{checkout_session_token}/selection`
- `POST /api/v1/payment-links/checkout-sessions/{checkout_session_token}/confirm`

در مسیر Point، currency و حدود خرید از Annex پذیرفته‌شدهٔ همان طرح و سیاست جاری بررسی می‌شوند؛ خالی بودن Currencies پروفایل تازه به‌خودی‌خود مانع نیست. در GET مقدار `new_commitment_allowed` و صلاحیت پیشنهاد خریدار را برای نمایش دکمهٔ تأیید اولیه بخوانید؛ این مقادیر تضمین ثبت تعهد نیستند. تأیید دوباره همهٔ شواهد جاری و مقصد پین‌شده را بررسی می‌کند. اگر provider مشترک مالی پیکربندی نشده باشد، شروع تعهد جدید رد می‌شود. هیچ وضعیت یا نتیجهٔ مالی را از `preview_only` استنباط نکنید. `preview_only=false` صرفاً نوع انتشار است.

### پیوست فنی: شکست قطعی پیش‌پرداخت، Retry و لغو امن

اگر تأیید مالی قبلاً ثبت شده و Financial Core پیش‌پرداخت را به‌طور قطعی `failed` یا `canceled` بدون وصول اعلام کند:

- در مهلت معتبر قرارداد، Checkout به `open` برمی‌گردد و همان قرارداد `payment_pending` حفظ می‌شود. Claim مالی صاحب اعتبار باقی می‌ماند.
- اگر `payment_retry_available=true` و `next_action=retry_payment` است، با همان نشست، شناسهٔ نسل پیشنهاد و **کلید Idempotency جدید برای تلاش جدید**، Confirm کنید. مثال: `{"expected_evaluation_generation":2}`. بازپخش همان Key و نسل تلاش جدید دیگری نمی‌سازد. Backend تلاش قبلی را از وضعیت جاری خودش تعیین می‌کند. پس از refresh همان فرمان را نگه دارید. URL فقط وقتی `payment_required=true` است قابل استفاده است.
- لینک باطل/تعلیق‌شده، مهلت گذشته یا شواهد مالی مبهم اجازهٔ Retry جدید نمی‌دهند؛ بازیابی فرمان قبلی محفوظ است.
- در صورت صرف‌نظر، `POST /api/v1/payment-links/checkout-sessions/{checkout_session_token}/cancel` یا مسیر nested متناظر را با JWT معتبر فراخوانی کنید. Backend مالکیت و همهٔ شواهد مالی را بررسی می‌کند؛ صرف timeout یا انقضای نشست مجوز لغو نیست.
- وضعیت `canceled` یا `expired` پایان مسیر است؛ `processing` یا ابهام مالی نیازمند بازخوانی/بازیابی همان عملیات است. وضعیت موفق تنها از سرور خوانده شود.

### مرز فروش شعبه‌دار

برای پذیرندهٔ دارای شعبه، گردش قبلی Participation و Payment Link مستقل است. مسیر فهرست شعبه‌ها `GET /api/v1/merchant/outlets` و شناسهٔ خارجی `external_outlet_id` است. در آن گردش `acceptance_point_id` به جای Outlet استفاده نمی‌شود. Outlet، POS و Website نیز از قاعدهٔ مشترک Retry همان Checkout پس از شکست قطعی قابل‌تلاش و حفظ Claim مالی استفاده می‌کنند. OTP در POS و Website در صورت نیاز تازه گرفته می‌شود؛ Payment Link از احراز هویت JWT استفاده می‌کند.


## ۱۰. وابستگی‌های محیطی و API ادمین

تمام مسیرهای تجاری بالا در Dev و Prod به‌صورت مشترک ثبت شده‌اند؛ تغییر Build به معنی حذف permission یا تعهد به آماده‌بودن اتصال‌های خارجی نیست. موارد باقی‌مانده برای اجرای واقعی:

| موضوع | کار Frontend / Backend |
| --- | --- |
| فهرست درخواست‌های Merchant | GET با application_id درخواست دقیق را بازیابی می‌کند؛ API فهرست همهٔ Draftهای Merchant منتشر نشده. شناسهٔ انتخاب‌شده را در ناوبری scoped نگه دارید؛ فهرست محلی مرجع حقیقت نیست. |
| Sales Channel | فهرست خواندنی از BNPL: `GET /api/v1/merchant/onboarding/sales-channels`؛ داده‌ها از RPC رسمی Merchant و Workspace معتبر خوانده می‌شوند. |
| Gateway Workspace | Envoy محلی و Hamravesh مسیرها و JWT و strip هدرهای Workspace دارند؛ Workspace Resolver مورد اعتماد وابستگی خارجی است. زیرساخت محیط باید resolution مجاز را فراهم کند؛ فرانت هدر trusted را spoof نکند. |
| PDF و CORS | Gotenberg، Template و Private storage آماده باشند؛ digest DTO و بایت PDF را تطبیق دهید، expose header در صورت نیاز با زیرساخت هماهنگ شود. |
| محیط مالی | readiness و حقیقت پول از FC؛ Fake Simulator مستقل فقط Dev و loopback، نه API مرورگر یا اثبات تسویهٔ واقعی. Swagger در هر دو Build تنها با gin.swagger.enabled فعال می‌شود. |
| سیاست و کاتالوگ | سیاست تجاری/Provisioning و plan/templateهای معتبر باید publish و پیکربندی شده باشند؛ نبود policy را با مقدار پیش‌فرض در فرانت پنهان نکنید. |

### APIهای استثنا و پنل ادمین (جدا از پنل پذیرنده)

مسیرها در هر دو Build و Gateway موجودند؛ فقط session ادمین با permission مربوطه، نه JWT پذیرنده. تمام مسیرها با Prefix /api/v1 هستند.

| Method | Path | Permission | Key | موفقیت |
| --- | --- | --- | --- | --- |
| GET | `/admin/merchant/onboarding/applications` | P-READ-ANY | خیر | 200 |
| GET | `/admin/merchant/onboarding/applications/{application_id}` | P-READ-ANY | خیر | 200 |
| GET | `/admin/merchant/onboarding/applications/{application_id}/reviews` | P-READ-ANY | خیر | 200 |
| POST | `/admin/merchant/onboarding/applications/{application_id}/review` | P-MANAGE-ANY | بله | 200 |
| POST | `/admin/merchant/acceptance-points/{acceptance_point_id}/lifecycle` | P-MANAGE-ANY | بله | 200 |
| GET | `/admin/merchant/acceptance-points/{acceptance_point_id}/lifecycle` | P-READ-ANY | خیر | 200 |
| GET | `/admin/merchant/acceptance-point-suspension-reviews` | P-READ-ANY | خیر | 200 |
| POST | `/admin/merchant/acceptance-points/{acceptance_point_id}/suspension-reviews/{review_id}/decision` | P-MANAGE-ANY | بله | 200 |

فهرست: query اختیاری `external_merchant_id` (UUID)، `stage`، `status` (draft/submitted/complete/blocked/review_required/retryable/rejected/retry_approved)، `limit` (۱–۱۰۰)، `after_id` (UUID)، `after_created_at` (RFC3339Nano)، `order` (asc/desc). cursor بعدی از meta.pagination؛ زوج cursor را مطابق پاسخ حفظ کنید. داده آرایهٔ external_merchant_id، application_id، created_at، status، details است.

جزئیات: query الزامی `external_merchant_id`؛ data شامل `onboarding_status: WizardStatus` و `review?` است. History همان query مالک الزامی و `before_revision` (اختیاری، exclusive)، `limit` ۱–۱۰۰؛ data شامل `events` و `next_before_revision?`. رویداد review شامل application_id، external_merchant_id، revision، stage، status، reason_code، reason اختیاری، actor_type، actor_subject_id، actor_tenant_id، actor_context_id، command_id، occurred_at است.

فرمان review با UUID Key و body:

```json
{
  "external_merchant_id": "88888888-8888-4888-8888-888888888888",
  "expected_review_revision": 1,
  "action": "retry",
  "reason": "شرایط بازآزمایی بررسی شد"
}
```

action یکی از approve/retry/reject، revision فعلی بالاتر از صفر و reason الزامی حداکثر ۵۰۰. پاسخ 200 رویداد review جدید؛ approve یا retry صرفاً اجازهٔ ادامهٔ بررسی‌های معمول را می‌دهد، نه پذیرش حقوقی از جانب پذیرنده، grant خودسرانه، فعال‌سازی Point یا مجوز مالی. رد فقط همان application را متوقف می‌کند.

lifecycle ادمین همان body/response بخش ۹ به‌علاوهٔ `external_merchant_id` الزامی در body است؛ actor_type=admin. انتقال و کنترل revision مشابه است؛ حق فعال‌سازی مستقیم وجود ندارد.

مسیرهای دستی ادمین زیر همچنان برای عملیات مجاز اختصاصی باقی‌اند؛ در فلو عادی Wizard از مرورگر Merchant فراخوانی نمی‌شوند:
- `POST /api/v1/admin/merchant/onboarding/acceptance-points/bind`
- `POST /api/v1/admin/merchant/onboarding/acceptance-points/eligibility`
- `POST /api/v1/admin/master-agreements/issue`
- `POST /api/v1/admin/master-agreements/{agreement_id}/activate`
- `POST /api/v1/admin/acceptance-point-annexes`
- `POST /api/v1/admin/acceptance-point-annexes/{agreement_id}/issue`
- `POST /api/v1/admin/acceptance-point-annexes/{agreement_id}/activate`

## ۱۱. چک‌لیست تحویل و آزمون تیم فرانت

| سناریو | معیار پذیرش |
| --- | --- |
| ورود پذیرندهٔ تازه | GET status، نبود Draft و شروع؛ بدون فرم هویت/شبا/شعبه |
| نمایش پیشرفت در موبایل و دسکتاپ | پنج قدم فارسی و وضعیت تکمیل/جاری/باقی‌مانده به روش واضح و قابل‌فهم، مثل نمونهٔ Stepper؛ جهت، شکل و محل CTA با تیم Frontend؛ عدم اتکا به رنگ تنها |
| پیشرفت مرحله بعد از refresh/relogin | دادهٔ واقعی همان Draft تعیین‌کنندهٔ تیک و مرحلهٔ جاری است؛ کلیک یا پاسخ 200 به‌تنهایی تیک ایجاد نمی‌کند؛ Master مؤثر مشترک مرحله تکراری نمی‌سازد |
| فهرست کانال‌ها با بیش از یک صفحه | GET با page_token تا انتها، نام nullable، فقط active قابل انتخاب؛ 200 empty با 503 متمایز، بدون Merchant API مستقیم |
| هیچ طرح واجد شرایط | no_eligible_plan و blocker صریح 200 به پیام قابل‌فهم تبدیل شوند؛ بدون انتخاب یا retry خودکار |
| رابط انتظار/خطا | Skeleton بدون پیشرفت ساختگی؛ CTA بعد از timeout فقط با بازخوانی وضعیت، عدم ارسال چندباره، نمایش پیام مناسب در 401/403/409/503 و review |
| پایان تاریخی ولی فروش مسدود | هر پنج قدم تکمیل تاریخی و در کنار آن badge هشدار آمادگی جاری؛ خرید آماده نشان داده نشود |
| انتخاب و Seal کانال اجتماعی یا وب‌سایت | فقط ID معتبر؛ revision جدید از سرور؛ بدون ثبت تکراری کانال |
| خروج و بازگشت | بازیابی application_id دقیق، همان سند و stage؛ بازکردن Draft جدید بدون قصد کاربر ممنوع |
| دو تب هم‌زمان | stale revision / conflict → refresh؛ به‌صورت خام retry نکنید |
| پاسخ گم‌شده | همان command UUID و payload؛ پیام موفقیت مضاعف/فرمان دوباره ایجاد نشود |
| advance بعد از Seal و رضایت | بدون body/Key؛ انتظار صحیح و بازخوانی پس از خطا؛ عدم فراخوانی API ادمین |
| یک یا چند طرح | یک طرح خودکار؛ چند گزینه انتخاب صریح؛ بازیابی offer با advance؛ منع جایگزینی ضمنی انتخاب |
| قرارداد Master | PDF واقعی نمایش داده شود، digest تطبیق داده شود؛ امکان تأیید پیش‌فرض وجود نداشته باشد |
| قرارداد Master از قبل مؤثر | ردکردن مرحلهٔ تکراری تأیید؛ استفاده از وضعیت سرور |
| مصوبه/Annex | شرایط دقیق هر طرح و Point (ارز/سقف/مدت/کمیسیون/تسویه)؛ پذیرش همهٔ پیوست‌ها مستقل، منع استفادهٔ سند یا digest قدیمی |
| نبود permission خواندن/پذیرش | خطای مناسب و عدم نمایش/پذیرش ناخواسته؛ عدم دسترسی به سند Merchant دیگر |
| application_review | حالت retryable / review_required / rejected / resolved به‌درستی و بدون جعل approval |
| FC قطع یا مقصد تغییر کرده | عدم نمایش فروش آماده؛ حفظ progress تاریخی و retry/reconciliation طبق Backend |
| فعال‌سازی و صدور لینک اول | advance بعد از همهٔ Annexها؛ revision صحیح و زوج طرح/نسخهٔ آماده، link منتشرشده و GET وضعیت؛ عدم ساخت URL نامعتبر |
| دو طرح یک Point | دو Annex و دو لینک مستقل؛ خرید با هر لینک صرفاً طرح پین‌شدهٔ خودش |
| lifecycle | suspend، resume به pending_readiness، بازفعال‌سازی پس از اعتبارسنجی، لینک قبلی نامعتبر، terminate پایانی و حفظ خرید قبلی |
| لینک باطل یا Rotate | نمایش نسخه‌ها و وضعیت، افشای توکن از GET ممنوع؛ حفظ سابقه و بررسی readiness |
| کانال دوم | Draft جدید؛ Master مشترک، Annex و AP مستقل؛ عملیات کانال دوم، اولی را غیرفعال نکند |
| وضعیت ناشناخته | نمایش امن/refresh؛ عدم ارسال عمل ناشناخته یا fallback به مسیر legacy |
| برابری route | همین APIها در Dev و Prod با permission، بدون تغییر URL؛ Swagger تابع config و Fake جدا |
| تست محیط واقعی | مرورگر → Gateway با JWT/Workspace واقعی → BNPL → Merchant/FC و Gotenberg؛ مجوز و CORS واقعی بررسی شود |
| خرید نخست | Resolve و Checkout به عنوان خریدار مجزا، با ارز Annex معتبر و نتیجهٔ واقعی FC؛ به صرف onboarding_complete=true موفق فرض نشود |

## ۱۲. مراجع کد و حدود اعتبار

مرجع نهایی رفتار عمومی، implementation در commit مبناست؛ Swagger و مستندات توضیحی در صورت اختلاف با کد، مبنای اول نیستند. مسیرهای زیر برای پیگیری و تطبیق آورده شده‌اند:

- [Router مشترک](../../pkg/adapter/restful/gin/routes/register.go)، [Bootstrap route](../../cmd/bnpl/bootstrap/route.go)
- [Onboarding HTTP routes](../../pkg/adapter/restful/gin/merchantparticipationrs/resource.go)، [DTOها](../../pkg/adapter/restful/gin/merchantparticipationrs/serdser.go)، [Status handler](../../pkg/adapter/restful/gin/merchantparticipationrs/get_wizard_status.go)
- [Draft use case](../../pkg/core/usecase/merchantparticipationuc/onboarding_draft.go)، [Wizard projection](../../pkg/core/usecase/merchantparticipationuc/onboarding_wizard.go)، [Advance use case](../../pkg/core/usecase/merchantparticipationuc/onboarding_advance.go)، [Bootstrap advance](../../cmd/bnpl/bootstrap/onboarding_advance.go)، [Plan selection](../../pkg/core/usecase/merchantparticipationuc/onboarding_plans.go)، [Advance handler](../../pkg/adapter/restful/gin/merchantparticipationrs/advance_application.go)، [Plans handler](../../pkg/adapter/restful/gin/merchantparticipationrs/select_onboarding_plans.go)، [Merchant lifecycle handler](../../pkg/adapter/restful/gin/merchantparticipationrs/merchant_point_lifecycle.go)، [Admin review handler](../../pkg/adapter/restful/gin/merchantparticipationrs/review_onboarding_application.go)
- [Wizard DB snapshot](../../pkg/adapter/db/postgres/merchantonboardingdraftrp/wizard_status.go)، [Application review](../../pkg/core/model/onboarding_application_review.go)
- [Agreement routes](../../pkg/adapter/restful/gin/agreementrs/resource.go)، [Agreement DTOها و binary response](../../pkg/adapter/restful/gin/agreementrs/serdser.go)، [Master automatic issuance](../../pkg/core/usecase/agreementuc/ensure_onboarding_master.go)، [Annex automatic issuance](../../pkg/core/usecase/agreementuc/ensure_onboarding_annex.go)، [رندر و ذخیره](../../pkg/core/usecase/agreementuc/generation_document.go)، [Gotenberg adapter](../../pkg/adapter/infrastructure/pdf/gotenberg/renderer.go)، [Annex terms](../../pkg/core/model/agreement_terms.go)، [Point limits](../../pkg/core/model/acceptance_point_commercial_terms.go)
- [Payment Link routes](../../pkg/adapter/restful/gin/merchantpaymentlinkrs/resource.go)، [Payment Link DTOها](../../pkg/adapter/restful/gin/merchantpaymentlinkrs/serdser.go)، [Point publication wiring](../../cmd/bnpl/bootstrap/point_payment_link.go)، [Buyer link routes](../../pkg/adapter/restful/gin/paymentlinkrs/resource.go)
- [Success envelope](../../pkg/adapter/restful/gin/serdser/success_response.go)، [Error envelope](../../pkg/adapter/restful/gin/serdser/error_response.go)، [Permissions](../../pkg/core/permission/catalog_merchant_panel.go)، [Workspace middleware](../../pkg/adapter/restful/gin/middleware/merchant_workspace.go)
- [Merchant reference](../../pkg/core/external/merchant/sales_channel_reference.go)، [Sales Channel list handler](../../pkg/adapter/restful/gin/merchantparticipationrs/list_onboarding_sales_channels.go)، [Sales Channel list UseCase](../../pkg/core/usecase/merchantparticipationuc/list_onboarding_sales_channels.go)، [Local Envoy](../../deploy/gateway/local/envoy/envoy.yaml)، [Hamravesh Envoy](../../deploy/gateway/hamravesh/envoy/envoy.yaml)
- [HTTP Draft E2E](../../test/e2e/merchant_onboarding_draft_http_test.go)، [HTTP Status E2E](../../test/e2e/merchant_onboarding_status_http_test.go)، [Fresh Merchant / master / annex E2E](../../test/e2e/fresh_merchant_master_issuance_test.go)، [Point lifecycle E2E](../../test/e2e/fresh_point_lifecycle_test.go)، [Payment Link HTTP E2E](../../test/e2e/point_payment_link_management_http_test.go)، [First purchase / multiple plans E2E](../../test/e2e/fresh_point_first_purchase_test.go)، [Wizard publication E2E](../../test/e2e/onboarding_wizard_publication_http_test.go)، [اسکریپت آزمون پذیرنده](../../scripts/test/merchant-onboarding/README.md)
- سند دامنه: [Merchant Onboarding V1](../architecture/merchant-onboarding-v1.md)؛ راهنمای lane قدیمی Outlet: [Merchant BNPL Enablement](merchant-bnpl-enablement.fa.md).

این نسخهٔ مستند از بازبینی ایستای سورس، wiring، route و تست‌های موجود تهیه شده است. این کار مستندسازی است، نه اجرای محیط واقعی یا ادعای اجرای مجدد suite. هیچ کد اجرایی، قرارداد مالی یا route جدیدی با این سند تغییر نمی‌کند. داده‌ها، UUIDها، تاریخ‌ها و برچسب‌های نمایشی مثال آموزشی‌اند.
