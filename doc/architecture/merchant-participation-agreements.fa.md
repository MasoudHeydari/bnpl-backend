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
