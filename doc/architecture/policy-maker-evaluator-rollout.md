# Managed policy evaluator rollout / انتشار نسخهٔ ارزیاب سیاست

The identity of a managed evaluator is the exact tuple
`(family, schema_version, evaluator_version)`. A published configuration revision
is not an evaluator revision. Never reuse an evaluator tuple after changing its
behavior. Keep a distinct executable constructor for every tuple referenced by
an effective assignment or a historical obligation that remains serviceable.

## Rolling upgrade

1. **Compatibility binary first.** Register the new tuple with its real factory
   as a non-current generation; keep the old tuple current. Roll this version
   out to every API replica, worker, scheduler, and administration consumer.
   Verify the exact tuple is available and the old and new implementations
   pass deterministic behavior checks. Do not publish or activate the new
   tuple during this rollout.
2. **Change the authoring generation.** Make the new tuple current while
   retaining the old executable as historical. Complete the authoring rollout
   before accepting new draft publication or activation: pause or route
   authoring actions during a mixed-writer rollout. The executable tuple in
   each effective assignment still controls its evaluation; the runtime
   selection precedence remains the code-owned family contract. If a family
   is changing its precedence, composition, or fact schema, review its
   activation and mixed-version runtime compatibility separately before
   promotion.
3. **Publish and activate with approval.** Use the new current tuple for new
   policies. Confirm that existing assignments continue to execute with their
   own tuple, historical obligations still use their immutable inputs, a
   replica with no warm cache gives the same result, and no unknown-generation
   errors appear. For checkout, historical reconstruction requires the exact
   published financing-plan version and business rule frozen on the decision
   allocation; the current financing-plan pointer is not a substitute.
4. **Rollback floor.** After a new tuple is present in any active assignment or
   obligation, do not roll back to a binary without that executable generation.
   Use the compatibility binary from step 1 (and pause new authoring if
   necessary) or ship a forward fix. An unknown generation is an operational
   error, never a business denial and never a fallback to the current policy.
   Remove a historical executable only after verifying no retained obligation
   or effective assignment can reference it. Rehearse this with a disposable DB.

## دستور عملیاتی

ابتدا نسخه‌ای منتشر کنید که ارزیاب جدید را بشناسد و اجرا کند، اما نسخهٔ قدیمی
هنوز مبنای ایجاد، انتشار و فعال‌سازی باشد. پس از آماده‌شدن تمام نمونه‌های API،
پردازشگرها و زمان‌بندها، ارزیاب جدید را مبنا کنید و نسخهٔ قبلی را برای تعهدات
گذشته نگه دارید. در دورهٔ ترکیب نسخه‌ها، انتشار و فعال‌سازی را متوقف یا فقط
به نمونه‌های هماهنگ هدایت کنید. پس از اولین استفاده، بازگشت تنها به نسخه‌ای
مجاز است که هر دو ارزیاب را اجرا کند. هنگام بازسازی تصمیم خرید، از نسخهٔ
منتشرشدهٔ طرح تأمین مالی و قاعدهٔ تجاری ثبت‌شده در تخصیص همان تصمیم استفاده
کنید، نه از نسخه‌های جاری. ارزیاب ناشناخته خطای عملیاتی است؛ با سیاست پیش‌فرض
جایگزین نشود.

Collections groups each customer's installments by the historical policy
reference stamped at origination. Each group runs its original evaluator;
blocking and uncertainty apply across groups, and default trigger IDs are
merged deterministically. Recovery also has to pass the opening decision's
pinned evaluator across the complete portfolio. Regardless of custom policy
output, due debt and unresolved financial facts still constrain origination
and recovery.
