# مرجع هماهنگی BNPL با تیم‌های دیگر

این پوشه فهرست مواردی است که بستن آن‌ها به قرارداد، دسترسی محیط مشترک یا اقدام یک تیم دیگر وابسته است. گزارش‌های تحویل، شواهد محلی را نگه می‌دارند؛ وضعیت هر هماهنگی در صفحهٔ تیم ثبت می‌شود. هیچ وضعیت `verified` یا `agreed` بدون شاهد مشترک ثبت نشده است.

| تیم/سطح همکاری | صفحه | مهم‌ترین وابستگی |
|---|---|---|
| Financial Core | [قراردادهای مالی](financial-core/README.md) | Option A، زمان قطعی شناخت، نتیجه/Recovery و Refund |
| Merchant Service | [مرجع فروشنده](merchant/README.md) | مرجع قانونی، Outlet/Presence و تازگی Projection |
| Identity و Customer Reference | [هویت و مرجع مشتری](identity/README.md) | مرز Subject/Customer/شخص/سازمان، مدارک اختیار |
| Gateway | [مسیرها و دسترسی‌ها](gateway/README.md) | جداسازی workspace و اعطای Permissionهای موجود |
| Notification | [ارسال و قالب‌ها](notification/README.md) | OTP و یادآوری با هویت سرویس، سقف عمر و رسید پذیرش |
| Infrastructure / Operations | [پیش‌نیازهای محیط](infrastructure/README.md) | provider، credential، Kafka، Redis، PDF و SLO |
| Frontend | [جریان‌های رابط](frontend/README.md) | تطابق با REST و وضعیت قطعی سمت سرویس |
| مدیر محصول / عملیات BNPL | [Policy Maker و شرایط تجاری](bnpl-operations/README.md) | انتشار Policyهای صریح و تنظیمات حقوقی تأییدشده |

`proposed`: طرح BNPL؛ `awaiting_confirmation`: تصمیم طرف مقابل لازم؛ `external_implementation_pending`: قابلیت upstream منتظر ارائه؛ `integration_pending`: شاهد محلی هست، آزمون مشترک باقی است؛ `verified` و `resolved` فقط همراه مرجع، محیط و تاریخ واقعی. Production blocker فقط در دامنه‌ای که در همان مورد مشخص شده صدق می‌کند.

مسیر کارهای بعدی: اول شمارهٔ پایدار موجود را جست‌وجو کنید؛ موارد تکراری یا حل‌شده را با ID جدید باز نکنید. اگر جایگزین شد، رابطهٔ `Superseded By` اضافه کنید. بعد از هر تصمیم، قرارداد/نسخه و شواهد و رفتار BNPL تا زمان فعال‌سازی را ثبت کنید. نبود شاهد اتصال واقعی را صریح ثبت کنید. این فایل‌ها آمادهٔ ارجاع‌اند؛ برای تیم‌ها ارسال نشده‌اند.

منابع تاریخی: [چک‌لیست‌های فازهای ۱ تا ۶](../integration/external-services-checklist.md) و [وضعیت عملیاتی](../delivery/production-readiness.md). بررسی نیازمندی‌های قبلی فقط برای جمع‌آوری موارد بین‌تیمی است و بازبینی مستقل فاز ۵ یا ۶ نیست. اصلاحات محلی مانند رد Merchant noop در Production، کنترل signing authority، و حصار نهایی Contract که در گزارش‌های قبلی بسته شده‌اند به‌عنوان نقص محلی دوباره باز نشده‌اند؛ گیت اتصال واقعی مستقل باقی است.

**فاز ۶:** موارد در همان شناسه‌های تیمی به‌روز شده‌اند: `MERCHANT-002/005`، `FC-001/002/009`، `IDENTITY-001`، `FRONTEND-001`، `GATEWAY-004`، `INFRA-001/002`، `NOTIFICATION-001` و `BNPL-OPS-004`. پذیرش تیم‌های مقابل، شواهد محیط مشترک و گیت‌های عرضه همچنان از اصلاحات داخلی جدا هستند.

**مرحلهٔ سوم Merchant Product Onboarding:** [رجیستر دریافت و تثبیت قرارداد رسمی و تحویل به Merchant](merchant/reference-v1-contract-register.md). این مسیر از برنامهٔ شش‌فازی و از راه‌اندازی مرحلهٔ چهارم جداست.
