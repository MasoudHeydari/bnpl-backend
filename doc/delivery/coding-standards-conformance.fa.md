# ممیزی انطباق کد و معماری BNPL

## دامنه و معیار

مبنای پیش از اصلاحات `a3998e1c` و نسخه‌های فاز اول `2a23a7af` (۹۹ مسیر)، فاز دوم `d610c4d5` (۱۲۴ مسیر) و فاز سوم `647f8ef0` (۱۸۲ مسیر) بودند. فاز سوم هنگام آغاز ممیزی از قبل کامیت شده بود. مجموع تغییرات سه فاز ۳۵۱ مسیر متمایز، شامل ۳۰۸ مسیر Go (با احتساب فایل تولیدشده یا حذف‌شده) بود. فهرست سه فاز و الگوهای کد بررسی شد؛ بررسی ساختاری و بازبینی دستی موارد هدفمند به معنی بازبینی مستقلِ تک‌تک خطوط و اثبات انطباق کامل نیست. این اصلاحات جدا و کامیت‌نشده‌اند.

تمام ۱۸ فایل `.cursor/rules/` (۸۰۵ خط) و `AGENTS.md` خوانده شدند. برای جهت‌یابی ارتباط بسته‌ها، پیکربندی و تراکنش‌ها از Graphify استفاده شد. هیچ Rule یا تنظیم Linter تغییر نکرد. اولویت: رفتار بیزینسی تأییدشده، قواعد پروژه، الگوی تثبیت‌شدهٔ ریپو، سپس قواعد عمومی Go.

| محور | قواعد خوانده‌شده | برخورد در ممیزی |
| --- | --- | --- |
| سبک و مستند بسته | `call-args-one-per-line`، `err-check-spacing`، `sibling-if-spacing`، `switch-case-spacing`، `package-doc-file` | بازبینی ساختار Go و موقعیت خطوط منتسب به سه فاز؛ اصلاح فراخوانی‌های بلند و فاصله‌گذاری قابل تشخیص؛ افزودن فایل صرفاً مستند برای بسته‌های تازه‌ای که نداشتند. |
| تزریق وابستگی و سنجه | `construct-time-deps`، `set-business-metrics` | مقایسه با سازنده و اتصال موجود؛ انتقال وابستگی اجباری به سازنده، بدون ساخت مسیر موازی برای سنجه یا تأمین‌کننده. |
| مرز داده و تراکنش | `conn-queryer-bind`، `conn-tx-at-start`، `identity-boundaries`، `strongly-typed-id`، `empty-list-get-200` | بررسی فنس مالک، اتصال Queryer و جدایی Conn از Tx، شناسه‌های نوع‌دار، شناسه‌های چندمنظوره و مسیر فهرست؛ بدون تغییر عمدی قرارداد HTTP، ترتیب تراکنش، هویت یا مبلغ. |
| ردیابی خطا | `op-error-traceability` | افزودن شناسهٔ عملیات به خطاهای داخلی منتخب، بدون تغییر پیام یا کد بیزینسی، و با حفظ زنجیرهٔ خطا. |
| ساخت و تحویل | `dockerfile-named-user`، `generated-code`، `graphify`، `scripts-test-flows`، `test-verification` | حساب نام‌دار در Dockerfileهای هدف؛ بدون دست‌کاری کد تولیدشده یا ساخت اسکریپت تست جدید در سورس؛ استفاده از مسیر آزمون رسمی ریپو. |

## یافته‌ها و اصلاحات

۱. **فاز اول:** بعضی مسیرهای مدیریت Policy، Queryer را مستقیم به تابع می‌دادند و فراخوانی‌های بلند چند آرگومان در یک خط داشتند. از متغیر محلی Queryer مطابق سایر مخزن‌ها استفاده شد و به خطای اتصال تاریخچهٔ Checkout شناسهٔ عملیات اضافه شد. همان رجیستری ارزیاب‌ها، ترتیب قفل و نسخهٔ تاریخی طرح تأمین مالی حفظ شدند.

۲. **فاز دوم:** مخزن صاحب اعتبار برای فنس بررسی محدوده بعد از ساخت UseCase نصب می‌شد و در زمان پردازش دوباره بابت nil بررسی می‌شد. حالا از مسیر پیکربندی و Bootstrap به سازندهٔ `customercredituc.New` تزریق می‌شود و همان‌جا بررسی می‌شود. کنترل شناسهٔ خالی همچنان برقرار است. اتصال‌های مستقیم Queryer در مسیرهای عضویت و اعتبار نیز اصلاح شدند. گزینهٔ A تغییر نکرد: Deny اتصال جدید را می‌بندد، Enrollment معتبر قبلی حفظ می‌شود و بازپرداخت و تطبیق تعهد قبلی تابع Policy جاری نیست.

۳. **فاز سوم:** خواندن پراکندهٔ چهار متغیر صادرکننده از Bootstrap حذف شد. بخش نوع‌دار `Usecases.AgreementIssuer` با همان نام متغیرهای استقرار از `configs/runtime.yaml` مقدار می‌گیرد. مقدار ناقص یا نسخهٔ نامعتبر اجازهٔ صدور توافق جدید نمی‌دهد و خواندن سابقه و بازپرداخت را متوقف نمی‌کند. منبع تولید قرارداد، مخزن طرف قرارداد برای فنس و مخزن رسید فرمان، در سازنده الزامی‌اند. آزمون‌ها منبع مصنوعی صریح دارند. ترتیب تراکنش، مبالغ توافق، شرایط امضاشده، رکوردهای پیشین و نتیجهٔ پرداخت معتبر تغییر نکردند.

الگوهای جایگزین از خود پروژه‌اند: `Usecases` و runtime YAML، تنظیم نوع‌دار `MerchantTerminal`، تزریق سازنده در Bootstrap، Queryer محلی در خواندن قرارداد، `clock.Clock` برای زمان بیزینسی، `cerr` و `%w` برای خطاها و ابزارهای موجود PostgreSQL و Gotenberg.

## موارد باز و حدود نتیجه

- ممیزیِ ساختاری و بررسی دستی هدفمند، انطباق مو‌به‌موی همهٔ ۳۵۱ مسیر را تأیید نمی‌کند. اتصال اختیاری و guardهای باقیمانده در تاریخچهٔ Policy، منبع Policy اعتبار، مشارکت پذیرنده، تسویه و پذیرش Checkout نیاز به بازبینی جداگانه دارد. این کنترل‌ها تا تعیین تکلیف و آزمون سازگاری مسیر اعتبار جدید و تعهد قدیمی، نباید به پیش‌فرض باز تبدیل شوند.
- بخشی از بسته‌های قدیمی هنوز فایل صرفاً مستند ندارند یا مواردی از سبک و شناسهٔ عملیات باقی مانده است. مواردی که به رفتار خطای عمومی، کامنت میان آرگومان‌ها یا دامنهٔ کنترل وابسته بودند کورکورانه تغییر نکردند. کد تولیدشده، Rule و Linter دست‌نخورده‌اند.
- اگر استقرار از فایل YAML سفارشی استفاده می‌کند، برای صدور جدید باید بخش صادرکننده را داشته باشد. اتصال زنده به سرویس‌های Merchant/Identity/Financial Core، صلاحیت حقوقی، ظرفیت تولید و انتشار در دامنهٔ این آزمون محلی نیستند.
- قرمز بودن Lint کل ریپو را از نتیجهٔ آزمون‌ها و از Lint خود وصله جدا بخوانید. هیچ Git Hook دور زده نشد.

## راستی‌آزمایی

- بیلد توسعه و تولید: exit 0
- آزمون عادی در مسیر الزامی `make test-all`: ۳٬۳۳۰ مورد، ۰ اجرا‌نشده، ۰ ناموفق و ۰ خطای اجرا (خروجی فرمان: 0).
- آزمون یکپارچهٔ PostgreSQL در همان `make test-all`: ۳٬۵۸۷ مورد، ۲ اجرا‌نشده، ۰ ناموفق و ۰ خطای اجرا (خروجی فرمان: 0).
- Race Detector روی بسته‌های مرتبط با PostgreSQL: ۲۷۸ مورد، ۱ اجرا‌نشده، ۰ ناموفق و ۰ خطای اجرا (خروجی فرمان: 0).
- آزمون‌های اجرا‌نشده: `pkg/adapter/db/postgres/invariants.TestPhase3EffectiveAgreementReadLoad`, `pkg/core/usecase/policymanagementuc.TestPostgreSQLPhase2CreditReadLoad`.

اجرای قبلی PostgreSQL موقت نسخهٔ ۱۸٫۷ با پیش‌فرض تصویر، در پاک‌سازی پایگاه آزمون با `DROP DATABASE ... WITH (FORCE)` متوقف شد. همان آزمون Policy بدون تغییر شرط‌ها، با `io_method=sync` روی تصویری مشتق از همان نسخه، در ۶٫۳۱ ثانیه پاس شد. در اجرای مجدد، `postgres -c io_method=sync` فقط در کانتینر موقت روی loopback استفاده شد. این تغییر فقط شیوهٔ زمان‌بندی I/O خود PostgreSQL است. synchronous_commit، سطح ایزولیشن، SQL، نقش‌ها، مهاجرت، کد، معیار پذیرش و تنظیمات Production تغییر نکردند؛ این ممیزی هیچ io_method به تنظیمات استقرار و اجرای ریپو اضافه نکرد. تنظیم واقعی I/O سامانهٔ عملیاتی خوانده نشد و زمان‌های این آزمون معیار ظرفیت تولید نیستند. نقش‌ها و پایگاه آزمون جدا و Gotenberg نسخهٔ ۸٫۲۰٫۱ موقت بود. آدرس رندرر به‌عنوان متغیر خط فرمان Make داده شد تا مقدار نمونهٔ پورت ۳۰۰۰ آن را نپوشاند. از پایگاه نهایی آزمون به‌صورت مستقیم نسخهٔ ۱۸٫۷، مقدار `sync`، منبع `command line`، پیش‌فرض `worker` و دامنهٔ `postmaster` خوانده شد. [مستندات PostgreSQL 18](https://www.postgresql.org/docs/18/runtime-config-resource.html#GUC-IO-METHOD) تأیید می‌کند این گزینه در شروع سرور اعمال می‌شود و `worker` پیش‌فرض PostgreSQL است، نه لزوماً مقدار Production.

## مقایسهٔ خطاهای Lint کل ریپو با خط مبنا

| خط مبنا | ایراد مبنا | ایراد نسخهٔ نهایی | محل تطبیق‌یافته | جابه‌جایی یکتا | تازه یا نامطابق | حذف‌شده یا نامطابق مبنا |
|---|---:|---:|---:|---:|---:|---:|
| `a3998e1c` | 2080 | 1555 | 1554 | 1 | 0 | 525 |
| `647f8ef0` | 1633 | 1555 | 1555 | 0 | 0 | 78 |

هر نسخه با کش مستقل Lint بررسی شد و نسخهٔ فعلی از مسیر واقعی پروژه اجرا شد. اجرای قبلی با کش مشترک بعضی مسیرها از جمله Swagger را به نسخهٔ دیگری نسبت داده بود و استثنای از قبل موجود پروژه روی آن‌ها اعمال نمی‌شد. هیچ استثنا یا تنظیمی را تغییر ندادیم.

تطبیق با مسیر نسبی، نام Linter، پیام و نگاشت سطر و ستون انجام شد. فقط در صورت یکتایی و یکسان بودن متن سطر، ایراد جابه‌جاشده تطبیق داده شد. کمتر شدن تعداد کل جای بررسی موارد نامطابق را نمی‌گیرد و وجود ایراد یعنی Lint کل ریپو سبز نیست.

## فهرست دقیق مسیرهای اصلاح‌شده

عدد مقابل مسیر، فازهایی را نشان می‌دهد که سابقهٔ تغییر در آن مسیر داشتند؛ «audit» یعنی مسیر پشتیبان تازه برای همین ممیزی. دو فایل گزارش در این فهرست تکرار نشده‌اند.

- `cmd/bnpl/bootstrap/agreement_issuer.go` (3)
- `cmd/bnpl/bootstrap/usecase.go` (1, 2, 3)
- `configs/runtime.yaml` (audit)
- `pkg/adapter/config/agreement_issuer.go` (audit)
- `pkg/adapter/config/agreement_issuer_test.go` (audit)
- `pkg/adapter/config/load.go` (audit)
- `pkg/adapter/config/usecase.go` (audit)
- `pkg/adapter/config/usecase_test.go` (audit)
- `pkg/adapter/db/postgres/agreementrp/generation.go` (3)
- `pkg/adapter/db/postgres/agreementrp/lineage.go` (3)
- `pkg/adapter/db/postgres/businesspartnermembershiprp/query.go` (2)
- `pkg/adapter/db/postgres/businesspartnermembershiprp/repo.go` (2)
- `pkg/adapter/db/postgres/commandreceiptrp/admin_lifecycle_integration_test.go` (2)
- `pkg/adapter/db/postgres/commandreceiptrp/commandreceiptrp.go` (audit)
- `pkg/adapter/db/postgres/commandreceiptrp/phase3_merchant_integration_test.go` (3)
- `pkg/adapter/db/postgres/commandreceiptrp/phase3_template_integration_test.go` (3)
- `pkg/adapter/db/postgres/commandreceiptrp/repo.go` (2)
- `pkg/adapter/db/postgres/creditaccountrp/guarantee.go` (2)
- `pkg/adapter/db/postgres/creditallocationrp/repo.go` (2)
- `pkg/adapter/db/postgres/creditownerrp/query.go` (2)
- `pkg/adapter/db/postgres/financingplanrp/admission.go` (3)
- `pkg/adapter/db/postgres/financingplanrp/repo.go` (3)
- `pkg/adapter/db/postgres/invariants/agreement_generation_integration_test.go` (3)
- `pkg/adapter/db/postgres/invariants/agreement_legal_record_integration_test.go` (3)
- `pkg/adapter/db/postgres/invariants/agreement_lineage_integration_test.go` (3)
- `pkg/adapter/db/postgres/invariants/agreement_read_load_integration_test.go` (3)
- `pkg/adapter/db/postgres/invariants/credit_generation_integration_test.go` (2)
- `pkg/adapter/db/postgres/invariants/guarantee_capacity_integration_test.go` (2, 3)
- `pkg/adapter/db/postgres/invariants/policy_revision_integration_test.go` (1)
- `pkg/adapter/db/postgres/invariants/privilege_verify.go` (1)
- `pkg/adapter/db/postgres/invariants/signing_authority_lifecycle_integration_test.go` (3)
- `pkg/adapter/db/postgres/managedpolicyrp/managedpolicyrp.go` (audit)
- `pkg/adapter/db/postgres/managedpolicyrp/repo.go` (1)
- `pkg/adapter/db/postgres/merchantfinancingeligibilityrp/repo.go` (3)
- `pkg/adapter/db/postgres/merchantprofilerp/repo.go` (3)
- `pkg/adapter/infrastructure/pdf/gotenberg/renderer_test.go` (3)
- `pkg/adapter/restful/gin/creditallocationrs/resource.go` (2)
- `pkg/adapter/restful/gin/customercreditrs/assign_initial_limit.go` (2)
- `pkg/adapter/restful/gin/customercreditrs/get.go` (2)
- `pkg/core/commandreceipt/commandreceipt.go` (audit)
- `pkg/core/commandreceipt/receipt.go` (2, 3)
- `pkg/core/merchantadmission/guard.go` (3)
- `pkg/core/merchantadmission/guard_postgres_test.go` (3)
- `pkg/core/model/agreement_terms_test.go` (3)
- `pkg/core/model/guarantee_capacity.go` (2)
- `pkg/core/model/guarantee_commitment_test.go` (2)
- `pkg/core/model/merchant_financing_catalog.go` (3)
- `pkg/core/model/signing_scope.go` (3)
- `pkg/core/policy/dynamicpolicy/checkout/configured/configured.go` (audit)
- `pkg/core/policy/dynamicpolicy/evaluator.go` (1)
- `pkg/core/policy/dynamicpolicy/resolver.go` (1)
- `pkg/core/policy/dynamicpolicy/trace_test.go` (1)
- `pkg/core/purchasegate/gate_test.go` (2)
- `pkg/core/purchasegate/guard.go` (2, 3)
- `pkg/core/usecase/agreementuc/accept.go` (2, 3)
- `pkg/core/usecase/agreementuc/generate.go` (3)
- `pkg/core/usecase/agreementuc/generation_document.go` (3)
- `pkg/core/usecase/agreementuc/generation_source.go` (3)
- `pkg/core/usecase/agreementuc/guarantee.go` (2, 3)
- `pkg/core/usecase/agreementuc/harness_test.go` (2, 3)
- `pkg/core/usecase/agreementuc/lifecycle.go` (2, 3)
- `pkg/core/usecase/agreementuc/owner_capacity.go` (2, 3)
- `pkg/core/usecase/agreementuc/read.go` (3)
- `pkg/core/usecase/agreementuc/replacement.go` (3)
- `pkg/core/usecase/agreementuc/signing_authority.go` (3)
- `pkg/core/usecase/agreementuc/template.go` (3)
- `pkg/core/usecase/agreementuc/usecase.go` (2, 3)
- `pkg/core/usecase/agreementuc/usecase_test.go` (2, 3)
- `pkg/core/usecase/businesspartnermembershipuc/activate.go` (2)
- `pkg/core/usecase/businesspartnermembershipuc/approve_eligibility.go` (2)
- `pkg/core/usecase/businesspartnermembershipuc/common.go` (2)
- `pkg/core/usecase/businesspartnermembershipuc/membership_postgres_integration_test.go` (2)
- `pkg/core/usecase/businesspartnermembershipuc/receipt.go` (2)
- `pkg/core/usecase/businesspartnermembershipuc/submit.go` (2)
- `pkg/core/usecase/businesspartnermembershipuc/suspend.go` (2)
- `pkg/core/usecase/businesspartnermembershipuc/termination.go` (2)
- `pkg/core/usecase/businesspartneruc/validate.go` (2)
- `pkg/core/usecase/collectionsuc/assess.go` (1)
- `pkg/core/usecase/collectionsuc/payment_components_integration_test.go` (2)
- `pkg/core/usecase/collectionsuc/versioned_evaluation_test.go` (1)
- `pkg/core/usecase/contractuc/create_payment_pending.go` (2, 3)
- `pkg/core/usecase/contractuc/merchant_admission.go` (3)
- `pkg/core/usecase/contractuc/merchant_admission_integration_test.go` (3)
- `pkg/core/usecase/creditallocationuc/eligibility.go` (2)
- `pkg/core/usecase/creditallocationuc/group.go` (2)
- `pkg/core/usecase/creditallocationuc/usecase.go` (2)
- `pkg/core/usecase/customercredituc/all_credits.go` (2)
- `pkg/core/usecase/customercredituc/assign_initial_limit_test.go` (2)
- `pkg/core/usecase/customercredituc/credit_request.go` (1, 2)
- `pkg/core/usecase/customercredituc/credit_request_deny_enrollment_integration_test.go` (2)
- `pkg/core/usecase/customercredituc/credit_request_grant_test.go` (1, 2)
- `pkg/core/usecase/customercredituc/credit_request_scope_integration_test.go` (2)
- `pkg/core/usecase/customercredituc/get_summary.go` (2)
- `pkg/core/usecase/customercredituc/get_summary_test.go` (2)
- `pkg/core/usecase/customercredituc/usecase.go` (2)
- `pkg/core/usecase/decisionuc/create.go` (1, 2, 3)
- `pkg/core/usecase/decisionuc/create_test.go` (1, 2)
- `pkg/core/usecase/decisionuc/installments.go` (1)
- `pkg/core/usecase/decisionuc/policy.go` (1)
- `pkg/core/usecase/decisionuc/revalidate.go` (1, 2, 3)
- `pkg/core/usecase/financingplanuc/activate_plan.go` (2, 3)
- `pkg/core/usecase/financingplanuc/create_plan.go` (2, 3)
- `pkg/core/usecase/financingplanuc/create_version.go` (2)
- `pkg/core/usecase/financingplanuc/publish_version.go` (2)
- `pkg/core/usecase/financingplanuc/retire_plan.go` (2)
- `pkg/core/usecase/financingplanuc/usecase.go` (2)
- `pkg/core/usecase/merchanteligibilityuc/catalog.go` (3)
- `pkg/core/usecase/merchanteligibilityuc/channel.go` (3)
- `pkg/core/usecase/merchanteligibilityuc/financing.go` (3)
- `pkg/core/usecase/merchanteligibilityuc/financing_version_integration_test.go` (3)
- `pkg/core/usecase/merchanteligibilityuc/harness_test.go` (3)
- `pkg/core/usecase/merchanteligibilityuc/usecase_test.go` (3)
- `pkg/core/usecase/merchantparticipationuc/activation.go` (3)
- `pkg/core/usecase/merchantparticipationuc/common.go` (3)
- `pkg/core/usecase/merchantparticipationuc/reference.go` (3)
- `pkg/core/usecase/merchantparticipationuc/review.go` (3)
- `pkg/core/usecase/merchantparticipationuc/submit.go` (3)
- `pkg/core/usecase/merchantparticipationuc/usecase_test.go` (3)
- `pkg/core/usecase/merchantsettlementuc/agreement_terms.go` (3)
- `pkg/core/usecase/policymanagementuc/capacity.go` (1)
- `pkg/core/usecase/policymanagementuc/capacity_integration_test.go` (1)
- `pkg/core/usecase/policymanagementuc/checkout.go` (1, 3)
- `pkg/core/usecase/policymanagementuc/checkout_history.go` (1)
- `pkg/core/usecase/policymanagementuc/collections.go` (1)
- `pkg/core/usecase/policymanagementuc/customer_financing_fee.go` (1)
- `pkg/core/usecase/policymanagementuc/evaluator.go` (1)
- `pkg/core/usecase/policymanagementuc/evaluator_execution_integration_test.go` (1)
- `pkg/core/usecase/policymanagementuc/evaluator_execution_test.go` (1)
- `pkg/core/usecase/policymanagementuc/evidence.go` (1, 2)
- `pkg/core/usecase/policymanagementuc/evidence_integration_test.go` (1)
- `pkg/core/usecase/policymanagementuc/evidence_test.go` (1)
- `pkg/core/usecase/policymanagementuc/initial_credit.go` (1)
- `pkg/core/usecase/policymanagementuc/merchant_agreement_terms.go` (3)
- `pkg/core/usecase/policymanagementuc/merchant_settlement.go` (1, 3)
- `pkg/core/usecase/policymanagementuc/phase2_load_integration_test.go` (2)
- `pkg/core/usecase/policymanagementuc/reorder.go` (1)
- `pkg/core/usecase/policymanagementuc/runtime.go` (1)
- `pkg/core/usecase/policymanagementuc/simulation_composition_integration_test.go` (1)
- `pkg/core/usecase/policymanagementuc/simulation_http_integration_test.go` (1)
- `pkg/core/usecase/policymanagementuc/simulation_runtime.go` (1)
- `pkg/core/usecase/policymanagementuc/usecase.go` (1)
- `test/support/commandreceiptfixture/commandreceiptfixture.go` (audit)
- `test/support/commandreceiptfixture/fixture.go` (3)
- `test/support/merchanttermsfixture/fixture.go` (3)
- `test/support/merchanttermsfixture/merchanttermsfixture.go` (audit)

- پیگیری انطباق، ترتیب تراکنش‌ها و قفل‌ها و رابط مخزن را عوض نکرد: Queryer محلی در `policymanagementuc/{evidence,runtime,usecase}.go`، شکستن فراخوانی طولانی تصمیم حاکمیتی، و پارامترهای تک‌خطی و شناسهٔ عملیات داخلی در `agreementuc/generation_source.go`.
- شش Queryer باقی‌مانده که در آرگومان پاس داده می‌شدند در خلاصهٔ اعتبار مشتری و تأیید طرح فروشنده به متغیر محلی منتقل شدند. ساخت پروفایل و خواندن snapshot عمداً دو مرحله با یک اتصال ماندند؛ ترتیب خواندن، قفل، تصمیم و ثبت شواهد تغییر نکرد.
- آزمون دقیق نسخهٔ Git جاافتادن fixture فاز دوم پس از تزریق وابستگی در سازنده را نشان داد. `customercredituc/assessor_test.go` از همان `personalRequestOwners` موجود در پروژه استفاده می‌کند. شرط‌های آزمون دست‌کاری نشدند. نتیجهٔ نسخهٔ پیش از اصلاح، نتیجهٔ نسخهٔ اصلاح‌شده نیست.
- در این ادامهٔ کار `nolint` تازه، تغییر Linter یا Hook، ویرایش کد تولیدشده، فاز چهارم، کامیت یا پوش انجام نشد. کامیت قبلی `23f9a230` جداگانه و با اجازهٔ صریح انجام شده بود؛ ادامهٔ حاضر بدون کامیت است.
- در کل ۳۱۴ فایل Go موجود و غیرتولیدشده در ۷۰ بسته فهرست شدند. مرور ساختاری وابستگی تازهٔ Core به Adapter/Bootstrap، خواندن مستقیم متغیر محیطی در کد Production، setter تازهٔ Metrics یا Queryer توکار پیدا نکرد؛ این کنترل جای خواندن معماری و تراکنش‌ها نیست. سه استثنای محدود تاریخی برای دو کد تجاری غیرمحرمانه و context آزمون امضا دست‌نخورده ماندند.
- معیار دائمی کارهای بعدی: قواعد مربوط و نمونهٔ موجود پروژه پیش از پیاده‌سازی خوانده شود؛ در پایان درستی تجاری، معماری و سبک کدنویسی جداگانه کنترل شوند.


## مسیر دقیق فایل‌های اصلاح‌شده در ادامهٔ ممیزی

نسخهٔ مرجع آزمون: `23f9a230` + SHA-256 `94843bda083e0d6bd556519bb3cea869b70f8a56538e9c8cf0455170e25c2b82`.

- `pkg/adapter/db/postgres/creditaccountrp/guarantee.go`
- `pkg/core/model/guarantee_capacity.go`
- `pkg/core/model/merchant_financing_catalog.go`
- `pkg/core/policy/dynamicpolicy/customerfinancingfee/policy.go`
- `pkg/core/policy/dynamicpolicy/merchantcommission/policy.go`
- `pkg/core/policy/dynamicpolicy/merchantsettlement/policy.go`
- `pkg/core/policy/dynamicpolicy/repaymentreminder/v1/policy.go`
- `pkg/core/purchasegate/guard.go`
- `pkg/core/repo/guarantee_credit_account.go`
- `pkg/core/usecase/agreementuc/common.go`
- `pkg/core/usecase/agreementuc/generation_source.go`
- `pkg/core/usecase/agreementuc/guarantee.go`
- `pkg/core/usecase/agreementuc/harness_test.go`
- `pkg/core/usecase/agreementuc/render.go`
- `pkg/core/usecase/businesspartnermembershipuc/common.go`
- `pkg/core/usecase/customercredituc/assessor_test.go`
- `pkg/core/usecase/customercredituc/credit_request.go`
- `pkg/core/usecase/customercredituc/get_summary.go`
- `pkg/core/usecase/customercredituc/shared_credit.go`
- `pkg/core/usecase/merchanteligibilityuc/catalog.go`
- `pkg/core/usecase/merchanteligibilityuc/common.go`
- `pkg/core/usecase/merchanteligibilityuc/financing.go`
- `pkg/core/usecase/policymanagementuc/evidence.go`
- `pkg/core/usecase/policymanagementuc/runtime.go`
- `pkg/core/usecase/policymanagementuc/usecase.go`

افزون بر تغییرهای قبلی: اصلاح مستندات قراردادهای export در شش فایل، حذف شش تابع بلااستفاده پس از بررسی ارجاع‌ها و فاصله‌گذاری نه دستور هم‌سطح. این اصلاحات Lint منطق یا معیار آزمون را عوض نکردند.

## اثر انگشت قواعد محلی

```text
cd0e7789cb303ef2e89bad6efe96f90cfcda2cd839c7f0fdc4ee2380ad1cdfea  .cursor/rules/call-args-one-per-line.mdc
73bc1a30a873dc7f0cb018fec6aee5b44050eea1a69ae32ee6860e4a163d930f  .cursor/rules/conn-queryer-bind.mdc
87cb6b7c797b6304e5dee3cf053c932441c4606c0ca65ccb98e5699522346506  .cursor/rules/conn-tx-at-start.mdc
7557fb137e1acea56d76878fe2d371850a108f9fac5a21c5290cd1f402dba424  .cursor/rules/construct-time-deps.mdc
7bc869606ca41ab391a62d02a74c5064f51a2166dbbce38b8acacd942f90847d  .cursor/rules/dockerfile-named-user.mdc
795e046bccf206ead1f51a1843d5ddd50f6daa6b6feefdb3db0237edd0e9ede7  .cursor/rules/empty-list-get-200.mdc
68879b29b541dc31af396d145047ecee91c186b989612190809cd76fa9d49afc  .cursor/rules/err-check-spacing.mdc
f2fb8d2c9f126946f3b917e5cad103bbf621e23504ce6b7ef18875f985cb270b  .cursor/rules/generated-code.mdc
f8acb02fb5f089ceffc96cf5d196d38f09d438ea77312ba45d280a238a49ccf2  .cursor/rules/graphify.mdc
eec8cd73e33d2a0fdb6b67eb401de3bf74cb0b843be3f652100459f0031f7514  .cursor/rules/identity-boundaries.mdc
4d1bf473d08718c6ad61f44782be640006bda5db5e783b5f86e18932623ef899  .cursor/rules/op-error-traceability.mdc
090c0708760aab144987c25a7bff722e920458f6122c430e72d6f15bb0b2e10e  .cursor/rules/package-doc-file.mdc
4bb2d28556abe67463f3ee0a76fd8f4add3485b3619986559525387e3cca0972  .cursor/rules/scripts-test-flows.mdc
ab54936576a21c1cbecfb910fa2835cdf67a06adbc7fbbc16079dd3f08d7897e  .cursor/rules/set-business-metrics.mdc
73ed52cb3c3388d42ce91e8a13aa1d95e0b5eab53c3fcb16bcb9539569858b3c  .cursor/rules/sibling-if-spacing.mdc
b2522a54c0bfe64866a0e725fd271767d5e337e6cbdb8500493ab9d582464b2f  .cursor/rules/strongly-typed-id.mdc
6fb32e1298b4a29caa1262c8df17d3a3e55d5fcae3d50604c04eda8e733a5362  .cursor/rules/switch-case-spacing.mdc
d0e67af804d6d3aca5032b24bd29fdf36a0b153afc5cacc81a72b028ce0dd848  .cursor/rules/test-verification.mdc
```

## اصلاح نهایی فاز سوم (P3-R01 تا P3-R05)

مبنا `4fd7c62d` روی شاخهٔ `feat/person-shared-credit-v1-20261124` است. وضعیت این بخش مربوط به همین دور است و نتیجهٔ تاریخی بخش‌های قبل را تغییر نمی‌دهد. در این دور Phase 4، Stage، Commit، Push یا استقرار Production انجام نشد.

### یافته‌ها، علت و اصلاح

| شناسه | علت و اصلاح | مسیر شاهد |
| --- | --- | --- |
| P3-R01 | نبود کنترل پذیرنده قبلاً به خواندن صرف پروفایل منجر می‌شد. `contractuc.New` اکنون پذیرش معتبر را الزامی می‌کند. بررسی اولیه خارج تراکنش و کنترل نهایی زیر Fence همان تراکنش است؛ بازپخش و تعهد تاریخی نیازمند پذیرش جدید نیستند. | `contractuc/{usecase,merchant_admission,create_contract}.go`، `merchantadmission/guard.go` و آزمون مسیر واقعی Prepare و Fence. |
| P3-R02 | تسویه می‌توانست بدون مخزن توافق‌نامه بر سیاست جاری تکیه کند. سازنده اکنون توافق‌نامه و سه نقش ارزیابی جاری، کمیسیون تاریخی و تسویهٔ تاریخی را الزامی می‌کند. توافق‌نامهٔ پذیرفته‌شدهٔ همان تعهد با شناسهٔ توافق، قالب، پذیرنده، ارز، طرح و کانال تطبیق داده می‌شود. خطای فنی به نرخ دیگری منجر نمی‌شود؛ فقط نبود/رد مشخص سیاست یا خروج از حدود امضاشده مسیر ارزیابی نسخهٔ تاریخی را باز می‌کند. مبلغ ثبت‌شده پیش از نیاز به ارزیابی دوباره بازپخش می‌شود. | `merchantsettlementuc/{usecase,agreement_terms,activation}.go`، آزمون‌های سازنده و خطای فنی و بازپخش و آزمون واقعی تسویه با شرایط امضاشده. |
| P3-R03 | کنترل ضمانت به وجود اختیاری قابلیت در زمان اجرا وابسته بود. قرارداد و دروازهٔ اعتبار اکنون Resolver را در سطح نوع اجباری می‌کنند. اعتبار شخصی می‌تواند به‌درستی بدون ضمانت باشد؛ اعتبار سازمانی نیازمند ضمانت معتبر و منطبق در همان تراکنش تعهد جدید است. تعهد تاریخی به ضمانت اولیه‌اش متصل می‌ماند. | `contractuc/{credit_usage_guard,merchant_admission}.go`، `purchasegate/guard.go` و آزمون‌های شواهد ضمانت و تراکنش. |
| P3-R04 | Runtime و بعضی همکاری‌های ضروری بعد از ساخت تزریق می‌شدند. Runtime اکنون مخزن تخصیص Checkout و تاریخچهٔ طرح را در سازنده می‌گیرد و بررسی می‌کند؛ حلقهٔ تزریق و setterهای ضروری حذف شدند. پیش‌نمایش از طرح مالی واقعیِ سیاست جاری می‌خواند، نه پیش‌فرض کامپایل‌شده. سقف مالی در زمان اعطای اعتبار همچنان از Policy جاری می‌آید. لغو به هماهنگ‌کنندهٔ تسویه و قفل مشتری، و مشارکت پذیرنده به توافق‌نامه و نویسندهٔ وضعیت نیاز دارد. | `cmd/bnpl/bootstrap/usecase.go`، کارخانه‌های Config و پکیج‌های `policymanagementuc`، `creditallocationuc`، `contractuc`، `merchantparticipationuc`، `checkoutsessionuc`، `decisionuc`، `customercredituc`، `collectionsuc`، `installmentlifecycleuc` و `repaymentreminderuc`. |
| P3-R05 | سازنده‌های فشرده، خطای ترکیبی مبهم، Queryer توکار و خطای داخلی بدون شناسه در دامنهٔ سه فاز اصلاح شد. کد خطای عمومی و نوع شناسه‌ها حفظ شد. | `agreementuc`، `merchantadmission`، `merchanteligibilityuc`، `merchantparticipationuc`، `commandreceipt` و `businesspartnermembershipuc`. |

### فهرست وابستگی‌ها و استثناها

- **الزامی برای کسب‌وکار و امنیت:** پذیرش نهایی، توافق‌نامه و نویسندهٔ وضعیت مشارکت پذیرنده، Runtime جاری و مخزن تاریخچهٔ Checkout. نبود سیاست لازم، تعهد جدید را می‌بندد نه بازپخش تعهد گذشته. اجرای مرجع تاریخی ثبت‌شده، جایگزین ضمنی سیاست جاری نیست.
- **الزامی مالی:** Resolver ضمانت، توافق‌نامهٔ پذیرفته‌شده برای تسویهٔ مشمول محاسبه، ارزیاب‌های مستقل تاریخی، هماهنگ‌کنندهٔ تسویه برای قرارداد و لغو، ارزیاب اعلان و قفل مشتری در لغو. خطای فنی نرخ دیگری انتخاب نمی‌کند. Financial Core مرجع حقیقت مالی است.
- **یک استثنای صریح در ساخت:** انقضای قرارداد باید نشست Checkout را در همان تراکنش هماهنگ کند، درحالی‌که Checkout نیز برای ایجاد قرارداد به Contract وابسته است. پیوند یک‌بار و به‌صورت کنترل‌شده برقرار می‌شود و قبل از خروج از Bootstrap بررسی می‌گردد؛ پیوند وصل‌نشده خطا برمی‌گرداند، نه موفقیت خالی. ترتیب قفل‌ها عوض نشده و این ممیزی مدعی نبود بن‌بست در تمام مسیرهای قبلی نیست.
- **اختیاریِ واقعی:** مشاهده‌گر رخدادهایی که نبودشان نتیجهٔ تراکنش یا پول را عوض نمی‌کند و کش داخلی با Fence نسخهٔ پایدار. خاموش‌بودن صریح قابلیت‌های حسابداری جای خالی Dependency را پر نمی‌کند. محدودیت قبلی دستورهای بازپرداخت دسته‌ای به‌صورت خطای بسته باقی مانده، نه نرخ جایگزین. Fixture آزمایشی در Bootstrap عملیاتی به کار نرفته است.
- `AGENTS.md` و هر ۱۸ فایل قواعد Cursor به‌صورت بازگشتی و نمونه‌های موجود پروژه بررسی شدند. برای پاس‌کردن آزمون، Rule، تنظیم Linter، Git Hook یا کد تولیدشده دست‌کاری نشد.

### فهرست تغییرات سورس محلی

SHA-256 پچ Go: `d5d86568c02d72e6ef8352cc32c9abce69f2207bc0671a9de093271368aa2470`. علامت M تغییر، D حذف، و A (local) فایل جدید Stageنشده است.

```text
M	cmd/bnpl/bootstrap/usecase.go
M	cmd/bnpl/bootstrap/usecase_test.go
M	pkg/adapter/config/load.go
M	pkg/adapter/config/merchant_settlement.go
M	pkg/adapter/config/usecase.go
M	pkg/adapter/config/usecase_test.go
M	pkg/adapter/db/postgres/commandreceiptrp/admin_lifecycle_integration_test.go
M	pkg/adapter/db/postgres/commandreceiptrp/phase3_merchant_integration_test.go
M	pkg/core/commandreceipt/receipt.go
M	pkg/core/merchantadmission/guard.go
M	pkg/core/model/agreement_terms.go
M	pkg/core/purchasegate/gate_test.go
M	pkg/core/purchasegate/guard.go
M	pkg/core/usecase/agreementuc/accept.go
M	pkg/core/usecase/agreementuc/generate.go
M	pkg/core/usecase/agreementuc/generation_document.go
M	pkg/core/usecase/agreementuc/generation_source.go
M	pkg/core/usecase/agreementuc/guarantee.go
M	pkg/core/usecase/agreementuc/guarantee_test.go
M	pkg/core/usecase/agreementuc/lifecycle.go
M	pkg/core/usecase/agreementuc/owner_capacity.go
M	pkg/core/usecase/agreementuc/replacement.go
M	pkg/core/usecase/agreementuc/signing_authority.go
M	pkg/core/usecase/agreementuc/usecase.go
M	pkg/core/usecase/businesspartnermembershipuc/activate.go
M	pkg/core/usecase/businesspartnermembershipuc/approve_eligibility.go
M	pkg/core/usecase/businesspartnermembershipuc/common.go
M	pkg/core/usecase/businesspartnermembershipuc/receipt.go
M	pkg/core/usecase/businesspartnermembershipuc/submit.go
M	pkg/core/usecase/businesspartnermembershipuc/termination.go
M	pkg/core/usecase/checkoutsessionuc/credit_kinds_preview.go
M	pkg/core/usecase/checkoutsessionuc/credit_kinds_preview_test.go
D	pkg/core/usecase/checkoutsessionuc/harness_credit_account_test.go
M	pkg/core/usecase/checkoutsessionuc/harness_test.go
M	pkg/core/usecase/checkoutsessionuc/usecase.go
M	pkg/core/usecase/checkoutsessionuc/usecase_test.go
M	pkg/core/usecase/collectionsuc/credit_guard_test.go
M	pkg/core/usecase/collectionsuc/fingerprint.go
M	pkg/core/usecase/collectionsuc/fingerprint_test.go
M	pkg/core/usecase/collectionsuc/lifecycle_integration_test.go
M	pkg/core/usecase/collectionsuc/usecase.go
M	pkg/core/usecase/contractuc/atomic_activation_integration_test.go
M	pkg/core/usecase/contractuc/cancel_test.go
M	pkg/core/usecase/contractuc/cancellation_saga.go
M	pkg/core/usecase/contractuc/checkout_payment_session_recovery_test.go
M	pkg/core/usecase/contractuc/create_contract.go
M	pkg/core/usecase/contractuc/credit_usage_guard.go
M	pkg/core/usecase/contractuc/expire_payment_pending_test.go
M	pkg/core/usecase/contractuc/fee_aware_activation_integration_test.go
M	pkg/core/usecase/contractuc/hosted_checkout_sync.go
M	pkg/core/usecase/contractuc/managed_policies_test.go
M	pkg/core/usecase/contractuc/merchant_admission.go
M	pkg/core/usecase/contractuc/merchant_admission_integration_test.go
M	pkg/core/usecase/contractuc/merchant_entitlement_test.go
M	pkg/core/usecase/contractuc/merchant_settlement.go
M	pkg/core/usecase/contractuc/origination_test.go
M	pkg/core/usecase/contractuc/submit_prepared_checkout_fulfillment_test.go
M	pkg/core/usecase/contractuc/usecase.go
M	pkg/core/usecase/contractuc/usecase_test.go
M	pkg/core/usecase/creditallocationuc/rule.go
M	pkg/core/usecase/creditallocationuc/rule_bench_test.go
M	pkg/core/usecase/creditallocationuc/rule_test.go
M	pkg/core/usecase/creditallocationuc/usecase.go
M	pkg/core/usecase/customercredituc/assess.go
M	pkg/core/usecase/customercredituc/assessor_test.go
M	pkg/core/usecase/customercredituc/assign_initial_limit_test.go
M	pkg/core/usecase/customercredituc/credit_request.go
M	pkg/core/usecase/customercredituc/credit_request_deny_enrollment_integration_test.go
M	pkg/core/usecase/customercredituc/credit_request_grant_test.go
M	pkg/core/usecase/customercredituc/credit_request_rule_test.go
M	pkg/core/usecase/customercredituc/credit_request_scope_integration_test.go
M	pkg/core/usecase/customercredituc/get_summary_test.go
M	pkg/core/usecase/customercredituc/usecase.go
M	pkg/core/usecase/decisionuc/create_test.go
M	pkg/core/usecase/decisionuc/fingerprint_test.go
M	pkg/core/usecase/decisionuc/revalidate_test.go
M	pkg/core/usecase/decisionuc/usecase.go
M	pkg/core/usecase/decisionuc/usecase_test.go
D	pkg/core/usecase/installmentlifecycleuc/managed_policies_test.go
M	pkg/core/usecase/installmentlifecycleuc/mark_due_overdue_test.go
M	pkg/core/usecase/installmentlifecycleuc/usecase.go
M	pkg/core/usecase/merchanteligibilityuc/catalog.go
M	pkg/core/usecase/merchanteligibilityuc/financing.go
M	pkg/core/usecase/merchanteligibilityuc/usecase.go
M	pkg/core/usecase/merchanteligibilityuc/usecase_test.go
M	pkg/core/usecase/merchantparticipationuc/activation.go
M	pkg/core/usecase/merchantparticipationuc/harness_test.go
M	pkg/core/usecase/merchantparticipationuc/reference.go
M	pkg/core/usecase/merchantparticipationuc/usecase.go
M	pkg/core/usecase/merchantparticipationuc/usecase_test.go
M	pkg/core/usecase/merchantsettlementuc/activation.go
M	pkg/core/usecase/merchantsettlementuc/activation_test.go
M	pkg/core/usecase/merchantsettlementuc/agreement_terms.go
M	pkg/core/usecase/merchantsettlementuc/agreement_terms_test.go
D	pkg/core/usecase/merchantsettlementuc/disabled.go
M	pkg/core/usecase/merchantsettlementuc/harness_test.go
M	pkg/core/usecase/merchantsettlementuc/settlement_integration_test.go
M	pkg/core/usecase/merchantsettlementuc/usecase.go
M	pkg/core/usecase/policymanagementuc/checkout_history.go
M	pkg/core/usecase/policymanagementuc/evaluator_execution_integration_test.go
M	pkg/core/usecase/policymanagementuc/evaluator_execution_test.go
M	pkg/core/usecase/policymanagementuc/evidence_test.go
M	pkg/core/usecase/policymanagementuc/initial_credit_test.go
M	pkg/core/usecase/policymanagementuc/lifecycle_integration_test.go
M	pkg/core/usecase/policymanagementuc/runtime.go
M	pkg/core/usecase/policymanagementuc/simulation_composition_integration_test.go
M	pkg/core/usecase/repaymentreminderuc/contract_state_test.go
M	pkg/core/usecase/repaymentreminderuc/dispatch_test.go
M	pkg/core/usecase/repaymentreminderuc/managed_policies_test.go
M	pkg/core/usecase/repaymentreminderuc/revalidation_test.go
M	pkg/core/usecase/repaymentreminderuc/schema_v2_test.go
M	pkg/core/usecase/repaymentreminderuc/usecase.go
M	test/e2e/confirm_saga_harness_test.go
M	test/support/agreementfixture/seed.go
M	test/support/managedpolicyfixture/options.go
A (local)	pkg/core/usecase/agreementuc/generation_source_test.go
A (local)	pkg/core/usecase/contractuc/hosted_checkout_sync_test.go
A (local)	pkg/core/usecase/contractuc/merchant_admission_test.go
A (local)	pkg/core/usecase/creditallocationuc/usecase_test.go
A (local)	pkg/core/usecase/decisionuc/financing_plan_preview.go
A (local)	pkg/core/usecase/policymanagementuc/runtime_dependencies_test.go
A (local)	test/support/contractfixture/contractfixture.go
A (local)	test/support/contractfixture/dependencies.go
```

### راستی‌آزمایی روی نسخهٔ تثبیت‌شده

- بیلدهای Development و Production هر دو با کد خروج ۰. سیم‌کشی صحیح Bootstrap و متوقف‌کردن ساخت در نبود مخزن تاریخچهٔ الزامی در آزمون‌ها بررسی شد.
- `make test-all` با کد خروج ۰: ۳٬۴۰۴ آزمون عادی، همه پاس و بدون پرش. گزارش اجرای یکپارچه ۳٬۶۶۶ مورد داشت: ۳٬۶۶۴ پاس، ۲ پرش، صفر شکست. فقط `TestPhase3EffectiveAgreementReadLoad` و `TestPostgreSQLPhase2CreditReadLoad` اجرا نشدند؛ هر دو آزمون بارِ اختیاری‌اند. شمارش دو نوبت هم‌پوشانی دارد و نباید جمعِ آزمون‌های یکتا تلقی شود.
- چهار آزمون هدفمند روی PostgreSQL واقعی پاس شدند: پذیرش نهایی در شش ترکیب از دو مدل تأمین مالی و سه کانال؛ فعال‌سازی با کارمزد و جدایی مواجههٔ اعتباری؛ تثبیت نرخ تاریخی تسویه و عدم جایگزینی در خطای فنی؛ و حفظ Enrollment قبلی، منع Enrollment جدید در Deny و امکان تمدید پس از Allow در Option A. کنترل‌های ناوردایی و سطح دسترسی پایگاه و رسید فرمان در مجموعهٔ یکپارچه اجرا شدند.
- چهار آزمون واقعی PDF پاس شدند: سند فارسی چندصفحه‌ای، مسدودسازی دریافت منبع بیرونی، مهلت زمانی و تولید بصری توافق‌نامهٔ پذیرنده و ضامن. پرش گذرای رندرر در نامزد قبلی به‌عنوان پاس شمرده نشد؛ آزمون هدفمند جدا و اجرای نهایی بدون پرش PDF بودند.
- PostgreSQL نسخهٔ ۱۸٫۷، مقدار `io_method=sync` از خط فرمان، پیش‌فرض `worker` و دامنهٔ `postmaster` را گزارش کرد. این تنظیم فقط روی نمونهٔ موقت محلی بود، نه تنظیم Production. رندر نیز روی Gotenberg موقت نسخهٔ ۸٫۲۰٫۱ انجام شد.
- فرمت Go و whitespace Git بدون ایراد. Graphify نمودار کد را بازسازی کرد؛ هفت ورودی SQL به‌دلیل نبود مفسر اختیاری آن وارد نمودار نشدند. آزمون PostgreSQL مستقل و واقعی بود.
- Lint خطوط تغییریافته با تگ‌های Development و Integration: ۰ ایراد، کد خروج ۰. Lint کل ریپو: کد خروج ۱، چون ۱٬۵۳۸ ایراد قدیمی باقی است. از خط مبنای تمیز `4fd7c62d` با ۱٬۵۵۵ ایراد، ۱٬۵۳۸ مورد به‌طور دقیق با فایل، Linter، پیام، خط و ستون منطبق و ۱۷ مورد دیگر گزارش نشدند. ایراد تازه‌ای پیدا نشد.
- کامپایل آزمایشیِ مجموعهٔ اختیاری E2E هم در نسخهٔ مبنا و هم در نسخهٔ کار به Fixtureهای قدیمی مانند `StartExternal` و `CreatePartnerOutput.Offer` برخورد. سیم‌کشی سازنده‌های در دامنه اصلاح شد. اجرای E2E کامل یا Financial Core زنده تأیید نشده است.
- Race Detector هدفمند با PostgreSQL: کد خروج ۰ در ۱۱ پکیج؛ از ۱٬۰۲۳ مورد، ۱٬۰۲۲ پاس و یک آزمون بارِ اختیاری فاز دوم اجرا نشد. هیچ شکست یا Race گزارش نشد. نسخهٔ محلی آمادهٔ بازبینی مستقل فاز سوم است؛ این نتیجه تأیید مستقل یا مجوز شروع فاز چهارم نیست.

## پیگیری بازبینی مستقل فاز ۴ (P4-R01 تا P4-R05)

خط مبنای واقعی این نوبت `da149ab2f97e088381abc1faeb7ea829d4fd57c6` است. هر ۱۸ فایل قوانین فهرست‌شده در بالا و `AGENTS.md` دوباره مطالعه شدند: Graphify، شناسهٔ نوع‌دار، اعتبارسنجی وابستگی اجباری در سازنده، الگوی Conn/Tx و Queryer، خروجی تولیدشده و الزام `make test-all`. اصلاحات از کارگرها، مرز تراکنش، Repository، لاگ و Snapshot فقط‌خواندنی موجود استفاده می‌کنند. کنترل‌های پایگاه داده در Schema و رجیستری اصلی قرار دارند، نه Fixture متفاوت از Production. تماس مالی خارج از تراکنش است و وضعیت محلی جای مدرک قطعی Financial Core را نمی‌گیرد. Swagger با ابزار پروژه بازتولید شد. هیچ قابلیت خارجی تأییدنشده‌ای در تنظیمات فعال نشد.

Lint کل خط مبنای Development، ۱٬۵۳۴ یافته دارد؛ این نتیجه به معنی پاک‌بودن کل ریپو نیست. مقایسهٔ یافته‌های تازه باید با مسیر، نام Linter، متن و نگاشت خط صورت بگیرد. [گزارش شواهد فاز ۴](phase-4-independent-review.fa.md) نسخهٔ دقیق آزموده‌شده و محدودیت‌ها را نشان می‌دهد. Hook، تنظیمات Lint و Staging دست‌نخورده‌اند و کامیتی ایجاد نشده است.

## نتیجه روی نسخهٔ آزموده‌شدهٔ فاز ۴

بیلدها و آزمون عملکردی محلی روی `b5454657` پاس شدند. Lint کل Development روی کامیت ۱٬۵۳۵ مورد و روی `da149ab2` ۱٬۵۳۴ مورد داشت. تنها اختلاف تازه در تطبیق مسیر، قاعده، پیام و خط، طول توضیح رجیستری بود. شکستن رشته در دو خط مقدار آن را تغییر نداد؛ Lint محدودهٔ Development + Integration و آزمون واحد بستهٔ محدودیت‌ها هر دو دوباره با Exit Code صفر پاس شدند. برای نتیجه‌های دقیق، موارد اجرا‌نشده و گیت‌های بیرونی [گزارش تحویل فاز ۴](phase-4-independent-review.fa.md) را ببینید.

## انطباق اصلاحات مستقل فاز ۵

دامنه، شاخهٔ فعلی Checkout بعد از بسته‌شدن فاز ۴ در دامنهٔ کاهش‌یافته است. هر ۱۸ فایل محلی `.cursor/rules/`، فایل `AGENTS.md`، الگوهای Runtime و Repository و گزارش‌های بازبینی قبلی مبنا بودند. Queryerها در Snapshot فقط‌خواندنی و در تراکنش موجود Bind می‌شوند. ثبت قرارداد جدید از همان Fenceها و شواهد ثابت استفاده می‌کند؛ فراخوانی مالی وارد تراکنش نشده است. شناسهٔ نسخه از نوع مشخص است. خطاهای معنایی جزئیات داخلی را به کاربر نشان نمی‌دهند و Guard از مسیر وابستگی سازندهٔ موجود الزامی است. Clock پروژه، احراز و OTP، تولید Swagger و تنظیمات Lint/Hook حفظ شدند.

نمایش طرح از مسیرهای نوشتن جدا شد و همهٔ خروجی‌های SQL موردنیاز اسکن سخت‌گیرانه از نظر نام ستون‌ها سازگار هستند. خطای فنی، تکرار قبلی و تعهد مالی جدید با هم اشتباه نمی‌شوند. [شواهد و موارد باز](phase-5-independent-review.fa.md#راستیآزمایی-و-نتیجه).

## انطباق اصلاحات مستقل فاز ۶

AGENTS.md و هر ۱۸ قاعدهٔ محلی Cursor (۸۰۵ خط) کامل خوانده شدند: call-args-one-per-line, conn-queryer-bind, conn-tx-at-start, construct-time-deps, dockerfile-named-user, empty-list-get-200, err-check-spacing, generated-code, graphify, identity-boundaries, op-error-traceability, package-doc-file, scripts-test-flows, set-business-metrics, sibling-if-spacing, strongly-typed-id, switch-case-spacing, test-verification. مرور کد شامل شناسهٔ نوع‌دار، تنظیمات و تزریق وابستگی اجباری، پرهیز از RPC داخل تراکنش، Conn و Tx، دامنهٔ پذیرنده و ساعت تزریقی، خطای معنایی و API و بازتولید Swagger و Mock بود. ترتیب قفل‌ها و حدود شواهد در سند معماری لینک آمده است. تنظیم I/O تولید یا سیاست Lint تغییر نکرد؛ دستورها و عددهای مقایسه در [گزارش فاز ۶](phase-6-independent-review.fa.md) ثبت می‌شوند.

Lint کل ریپو با حافظهٔ تازه: ۱٬۵۲۷ مورد در مبنا، ۱٬۵۲۳ مورد در نامزد، هر ۱٬۵۲۳ مورد قابل انتساب به خطوط نسخهٔ مبنا؛ چهار مورد رفع شد. Lint خطوط تغییرکرده در تگ توسعه و یکپارچه صفر ایراد داشت. اجرای کل ریپو به دلیل ایرادهای موجود خروج ۱ داشت و تنظیمات Lint عوض نشد.

### پیگیری راستی‌آزمایی نهایی فاز ۶

`AGENTS.md` و هر ۱۸ قانون محلی دوباره بررسی شدند. آزمون‌های تغییرکرده با دادهٔ آزمایشی سیاست مدیریت‌شده، شناسه‌های نوع‌دار، ساعت تزریق‌شده، محیط Gin و PostgreSQL موجود و بدون تغییر حفاظت‌های بیزینسی نوشته شدند. سورس تولید، خروجی تولیدشده، پیکربندی Lint، hook و تنظیمات استقرار تغییر نکردند. مقایسهٔ هم‌مسیر آرشیو با برچسب E2E و Integration هر ۱٬۸۲۷ یافتهٔ قبلی را تطبیق داد و یافتهٔ تازه‌ای نداشت. [شواهد نسخهٔ آزموده‌شده](phase-6-independent-review.fa.md#نسخهٔ-راستیآزماییشدهٔ-مجموعهٔ-موجود).
