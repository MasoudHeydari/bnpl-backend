# مشارکت پذیرنده، صلاحیت، و توافق‌نامه‌ها (فاز ۳)

## دامنه

فاز ۳ **BNPL را منبع حقیقت** برای ورود تجاری پذیرنده به فروش BNPL، توافق‌نامه‌های
همکاری/ضمانت، و صلاحیت طرح تأمین مالی و کانال خرید می‌کند. Merchant Reference همچنان
منبع حقایق عملیاتی/تجاری شعبه است؛ دیگر با پرچم‌های allow مجوز اعتبار BNPL نمی‌دهد.

نسخهٔ انگلیسی:
[`merchant-participation-agreements.md`](merchant-participation-agreements.md).

## تفکیک اختیار

| موضوع | مالک | توضیح |
| --- | --- | --- |
| وضعیت تجاری شعبه، حضور، فقط آماده‌سازی سفارش | Merchant Reference | فقط حقایق تجاری `GetOutlet` |
| چرخهٔ درخواست مشارکت | BNPL | پنل HTTP + ادمین؛ اعلان outbox اختیاری |
| توافق همکاری/ضمانت + PDF | BNPL | قالب، پذیرش، SigningAuthority |
| صلاحیت طرح و کانال خرید | BNPL | درخواست → تأیید/رد/تعلیق/لغو ادمین |
| اجازهٔ ایجاد اعتبار جدید | گیت‌های محلی BNPL | ACTIVE بودن پروفایل، توافق، صلاحیت، ظرفیت ضمانت |
| اختیارات امضا | BNPL | جدا از AuthZ / نقش پنل |

پذیرش (`admission.go`) فقط وقتی موفق است که شعبه ACTIVE باشد،
order-preparation-only نباشد، نسخه‌ها سازگار باشند، و کانال خرید با حضور شعبه
هم‌خوان باشد. پرچم‌های `BnplOutletAccess` **نادیده** گرفته می‌شوند.

## مشارکت

- پنل: `POST/GET /api/v1/merchant/participations`
- ادمین: `/api/v1/admin/merchant/participations` (+ `review` / `approve` / `reject`)
- هویت پذیرنده همیشه از `AuthContext` درگاه می‌آید، نه از بدنهٔ درخواست.
- تأیید درخواست ممکن است پروفایل BNPL را بسازد/لینک کند؛ به‌تنهایی فروش اعتبار را فعال نمی‌کند.
- مصرف Kafka درخواست مشارکت و `ReportProgress` حذف شده‌اند.

### مرز ثبت‌نام محصول BNPL

ثبت پایه، هویت حقوقی/تجاری، Outlet و Presence و عضویت در Workspace با Merchant
است. BNPL جداگانه Actor احرازشده، Permission عملیات و Workspace معتبر را کنترل
می‌کند. فرمان سراسری فقط با `ALL_OUTLETS`؛ Scope انتخابیِ خالی مجوز گسترده
نمی‌دهد. در ثبت نیابتی، ادمین Actor باقی می‌ماند و پذیرندهٔ هدف جدا اعتبارسنجی
می‌شود. بازپخش فرمان هم مشمول کنترل مجوز جاری است.

`merchant_profiles.id` داخلی، `external_merchant_id` متعلق به Merchant، و
`external_subject_id` متعلق به Identity است. مرجع Identity تا دریافت نگاشت
معتبر می‌تواند خالی باشد؛ از Subject مدیر یا شناسهٔ Merchant پر نمی‌شود.
رابطهٔ داخلی به کلید BNPL ارجاع می‌دهد؛ درخواست قبل از تشکیل پروفایل می‌تواند
مرجع خارجی پذیرنده را نگه دارد. [استاندارد مالکیت شناسه](../architecture.md#identifier-ownership-and-coding-standard).

ثبت اولیه بدون Outlet مجاز است، ولی فعال‌سازی همچنان به Outlet معتبر فروش،
درخواست مصوب، توافق‌نامهٔ مؤثر و کنترل نسخه نیاز دارد.
`GET /api/v1/merchant/participation/status` فقط نمای تجمیعیِ وضعیت واقعی BNPL
است و نبود درخواست/پروفایل پاسخ عادی است. آمادگی تسویه تا دریافت شاهد معتبر
نامعلوم می‌ماند؛ این قرارداد بیرونی شرط عرضهٔ ثبت و فروش تازه است.

## صلاحیت

- تأمین مالی: `/api/v1/merchant/financingeligibilities` و مسیرهای ادمین approve/reject/suspend/revoke
- کانال خرید: `/api/v1/merchant/purchasechanneleligibilities` و مسیرهای ادمین متناظر
- صلاحیت تأییدشده لازم است اما برای فروش کافی نیست.

## توافق‌نامه‌ها

| نوع | طرف | هدف |
| --- | --- | --- |
| `merchant_cooperation` | پروفایل پذیرنده | همکاری قانونی فروش BNPL |
| `organizational_credit_guarantee` | شریک تجاری | سقف اعتبار سازمانی |

قالب نسخه‌دار HTML (`html/template`) → تولید توافق با رندر منجمد → تبدیل HTML→PDF
توسط سرویس مستقل **Gotenberg** (فونت Vazirmatn، بدون Chromium داخل ایمیج BNPL) →
ذخیره یک‌باره در object storage با SHA-256 روی بایت‌های PDF → پذیرش با
SigningAuthority معتبر روی همان هش سند. اسناد تاریخی فقط از blob ذخیره‌شده سرو
می‌شوند و دوباره رندر نمی‌شوند. فراخوانی Gotenberg خارج از تراکنش دیتابیس است.

## ظرفیت ضمانت

`agreementuc.GuaranteeValidator` به `businesspartneruc` وصل شده است.
`EnsureActiveGuarantee` همان `AssertCapacity(..., 0)` است. افزایش سقف اعتبار
سازمانی و checkout سازمانی از طریق `OwnerCapacityChecker` /
`purchasegate.Guard` ظرفیت را بررسی می‌کنند. دفتر ضمانت موازی وجود ندارد.

## مسیرها

مسیرهای سلسله‌مراتبی بدون kebab-case؛ از جمله
`/api/v1/admin/merchant/participations` و `/api/v1/admin/business/partners`.
لیست خالی GET با HTTP 200 و `[]` برمی‌گردد.

## خارج از دامنه (فاز ۴+)

تسویهٔ پرداخت‌کننده سازمانی و بازگرداندن پرچم‌های allow مرچنت به‌عنوان مجوز.

## مرز عملیات تازه و تاریخچه پس از بازبینی داخلی

Agreement و Participation تازه به انتساب حقوقی معتبر و غیرصفر به Merchant و Subject تأییدشدهٔ جاری نیاز دارند. پیش از پذیرش و فعال‌سازی Agreement تازه، مرجع تجاری خارج از تراکنش خوانده می‌شود؛ تراکنش به‌ترتیب رسید، طرف، Agreement و حصار نسخه را کنترل می‌کند. مسیر صدور زیر قفل همان طرف، پیش از ثبت نهایی سند ساعت تزریق‌شده را می‌خواند و در `now >= valid_until` صدور را نمی‌پذیرد. Participation از همان مرجع Merchant و Outlet خودش استفاده می‌کند. تصمیم دربارهٔ پرداخت مؤثر یا برداشت مالی تازه فقط در گیت نهایی origination معتبر است؛ پیشنهاد موقت تعهد نیست. نمایش وضعیت و Catalog از snapshot محلی استفاده می‌کنند و سند اشتباه را مؤثر یا قابل امضا نمی‌نمایانند. خطای پروتکل با رد تجاری تفاوت دارد؛ سابقه، replay مجاز و تعهد ثبت‌شده تغییر نمی‌کنند. [گزارش اصلاحات](../delivery/merchant-product-onboarding-final-remediation.fa.md).
