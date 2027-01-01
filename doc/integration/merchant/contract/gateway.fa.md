# Gateway → BNPL: قرارداد Workspace v1

برای هر مسیر محافظت‌شدهٔ پنل، Envoy هویت کاربر و audience توکن را اعتبارسنجی می‌کند، همهٔ هدرهای هویتی ورودی (از جمله هر سه هدر Workspace) را حذف می‌کند، و `ResolveMerchantWorkspace` را از مسیر مورد اعتماد Gateway با mTLS و proof فراخوانی می‌کند. نتیجه به Subject، Context، Membership و Tenant همان درخواست محدود است. دادهٔ مسیر یا بدنه جای نتیجهٔ Resolver نیست. BNPL این هدرها را فقط از Gateway احرازشده می‌پذیرد و مسیر مستقیم قابل استفاده برای تزریق هدر نیست. عدم دسترسی یا خطای Resolve مجوز باز نمی‌کند.

| هدر | قرارداد |
|---|---|
| `x-auth-merchant-id` | یک UUID canonical کوچک‌حرف از نتیجهٔ Resolve؛ نه Subject ID |
| `x-auth-outlet-scope` | دقیقاً `ALL_OUTLETS` یا `SELECTED_OUTLETS` |
| `x-auth-outlet-ids` | یک مقدار هدر، JSON Array از UUIDهای canonical یکتا؛ Gateway به صورت فشرده serialize می‌کند |

هر سه هدر الزامی‌اند. برای `ALL_OUTLETS` آرایه باید دقیقاً از نظر معنایی خالی باشد؛ برای `SELECTED_OUTLETS` آرایهٔ خالی یعنی هیچ Outlet. هدر غایب، چندمقداری، مقدار ناشناخته، UUID نامعتبر، عضو تکراری، JSON نامعتبر یا آرایهٔ غیرخالی همراه `ALL_OUTLETS` باید رد شود. در صورت عبور از ظرفیت هدر، نتیجه کوتاه نشود و درخواست مجاز نشود. هدرها به‌تنهایی Permission نیستند.

نمونهٔ هدر در `examples/workspace-headers.json`. مقادیر آرایه در این فایل **رشتهٔ هدر** هستند، نه آرایهٔ خام در HTTP.

## سطح عملیات

| عملیات | Scope و کنترل |
|---|---|
| مشاهده Terminal | `ALL_OUTLETS` یا Outlet در `SELECTED_OUTLETS` + Permission مستقل **مشاهده** |
| ساخت Terminal، چرخش و لغو Credential | `ALL_OUTLETS` یا Outlet در `SELECTED_OUTLETS` + Permission همان عملیات مدیریت؛ مسیر و DB هر دو به Merchant و Outlet محدود شوند |
| تنظیمات اعتباری یا تنظیمات کل Merchant | فقط `ALL_OUTLETS` + Permission همان عملیات |
| گزارش/فروش | Permission مشاهدهٔ همان منبع؛ گزارش شعبه‌ای فقط در محدودهٔ مجاز، گزارش غیرقابل تفکیک سراسری فقط `ALL_OUTLETS` |

مسیرهای پیشنهادی BNPL: `GET/POST /api/v1/merchant/outlets/{external_outlet_id}/terminal`، `POST /api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/rotate`، `POST /api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/{credential_id}/retire`. این‌ها هنوز inventory نهایی Gateway نیستند؛ BNPL ماتریس نهایی method + path + permission + scope را می‌دهد. تا تأیید Resolver و نصب ماتریس، مسیرهای محافظت‌شده بسته می‌مانند. نام Permissionها در این بسته تعیین نشده است. عملیات مشاهده نباید مطلقاً مجوز ایجاد، چرخش یا لغو بدهد.

برای خرید، Outlet را از Terminal/Credential احرازشده به دست آورید؛ اگر در ورودی آمده باید دقیقاً مطابق باشد. هم در خواندن و هم در تغییر داده، تعلق Terminal، Credential و Outlet به همان Merchant را داخل Query کنترل کنید. لغو امنیتی Credential با Permission معتبر به فعال بودن Outlet وابسته نیست.
