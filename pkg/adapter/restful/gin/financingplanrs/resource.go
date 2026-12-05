package financingplanrs

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financingplanuc"
)

type resource struct {
	uc *financingplanuc.UseCase
}

// Register attaches the administrative Financing Plan routes. It mounts only
// on the gateway-authenticated API group; actor identities always come from
// the trusted authentication context, never from request bodies. A nil use
// case registers nothing.
func Register(router *gin.RouterGroup, uc *financingplanuc.UseCase) {
	if uc == nil {
		return
	}

	rs := &resource{uc: uc}

	auth := middleware.AuthContext()
	read := auth.RequireAny(permission.FinancingPlansReadAny)
	manage := auth.RequireAny(permission.FinancingPlansManageAny)

	router.GET("/admin/financing-plans", read, rs.list)
	router.POST("/admin/financing-plans", manage, rs.create)
	router.GET("/admin/financing-plans/:plan_id", read, rs.get)
	router.POST("/admin/financing-plans/:plan_id/versions", manage, rs.createVersion)
	router.GET("/admin/financing-plans/:plan_id/versions/:version_id", read, rs.getVersion)
	router.POST("/admin/financing-plans/:plan_id/versions/:version_id/publish", manage, rs.publish)
	router.POST("/admin/financing-plans/:plan_id/versions/:version_id/activate", manage, rs.activate)
	router.POST("/admin/financing-plans/:plan_id/retire", manage, rs.retire)
}

// list handles GET /api/v1/admin/financing-plans.
//
//	@Summary		List financing plans
//	@Description	A
//	@Description	n
//	@Description
//	@Description	e
//	@Description	m
//	@Description	p
//	@Description	t
//	@Description	y
//	@Description
//	@Description	l
//	@Description	i
//	@Description	s
//	@Description	t
//	@Description
//	@Description	i
//	@Description	s
//	@Description
//	@Description	a
//	@Description
//	@Description	s
//	@Description	u
//	@Description	c
//	@Description	c
//	@Description	e
//	@Description	s
//	@Description	s
//	@Description	f
//	@Description	u
//	@Description	l
//	@Description
//	@Description	2
//	@Description	0
//	@Description	0
//	@Description
//	@Description	r
//	@Description	e
//	@Description	s
//	@Description	p
//	@Description	o
//	@Description	n
//	@Description	s
//	@Description	e
//	@Description	.
//	@Description	Requires bnpl:financingplans:read:any.
//	@Tags			Financing Plans Admin
//	@Produce		json
//	@Param			status	query	string	false	"Filter by status: draft, active, or retired"
//	@Param			credit_kind	query	string	false	"Filter by registered credit kind code"
//	@Param			limit	query	int	false	"Page size, 1 to 100 (default 50)"
//	@Param			after	query	string	false	"Exclusive keyset cursor: the next_after_code of the previous page"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:financingplans:read:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	ListSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/financing-plans [get]
func (rs *resource) list(c *gin.Context) {
	limit := 0

	if raw := c.Query("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			serdser.SerErr(c, cerr.InvalidArgument(errInvalid("limit")))

			return
		}

		limit = parsed
	}

	output, err := rs.uc.List(c.Request.Context(), financingplanuc.ListInput{
		Status:     model.FinancingPlanStatus(c.Query("status")),
		CreditKind: model.CreditKind(c.Query("credit_kind")),
		AfterCode:  c.Query("after"),
		Limit:      limit,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondRead(c, http.StatusOK, toListResponse(output))
}

// create handles POST /api/v1/admin/financing-plans.
//
//	@Summary		Create a draft financing plan
//	@Description	A
//	@Description
//	@Description	p
//	@Description	l
//	@Description	a
//	@Description	n
//	@Description
//	@Description	s
//	@Description	t
//	@Description	a
//	@Description	r
//	@Description	t
//	@Description	s
//	@Description
//	@Description	a
//	@Description	s
//	@Description
//	@Description	a
//	@Description
//	@Description	d
//	@Description	r
//	@Description	a
//	@Description	f
//	@Description	t
//	@Description
//	@Description	w
//	@Description	i
//	@Description	t
//	@Description	h
//	@Description	o
//	@Description	u
//	@Description	t
//	@Description
//	@Description	v
//	@Description	e
//	@Description	r
//	@Description	s
//	@Description	i
//	@Description	o
//	@Description	n
//	@Description	s
//	@Description	.
//	@Description
//	@Description	A
//	@Description
//	@Description	d
//	@Description	u
//	@Description	p
//	@Description	l
//	@Description	i
//	@Description	c
//	@Description	a
//	@Description	t
//	@Description	e
//	@Description
//	@Description	c
//	@Description	o
//	@Description	d
//	@Description	e
//	@Description
//	@Description	i
//	@Description	s
//	@Description
//	@Description	r
//	@Description	e
//	@Description	p
//	@Description	o
//	@Description	r
//	@Description	t
//	@Description	e
//	@Description	d
//	@Description
//	@Description	a
//	@Description	s
//	@Description
//	@Description	4
//	@Description	0
//	@Description	9
//	@Description	.
//	@Description	Requires bnpl:financingplans:manage:any.
//	@Tags			Financing Plans Admin
//	@Accept			json
//	@Produce		json
//	@Param			body	body	createPlanRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:financingplans:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		201	{object}	PlanSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		201	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		201	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		201	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/financing-plans [post]
func (rs *resource) create(c *gin.Context) {
	var req createPlanRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	plan, err := rs.uc.CreatePlan(c.Request.Context(), financingplanuc.CreatePlanInput{
		Code:       req.Code,
		Name:       req.Name,
		CreditKind: req.CreditKind,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondWrite(c, http.StatusCreated, toPlanResponse(plan))
}

// get handles GET /api/v1/admin/financing-plans/{plan_id}.
//
//	@Summary		Get a financing plan with its versions
//	@Description	Requires bnpl:financingplans:read:any.
//	@Tags			Financing Plans Admin
//	@Produce		json
//	@Param			plan_id	path	string	true	"Financing plan UUID"	format(uuid)
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:financingplans:read:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	DetailSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/financing-plans/{plan_id} [get]
func (rs *resource) get(c *gin.Context) {
	planID, ok := planIDParam(c)
	if !ok {
		return
	}

	detail, err := rs.uc.Get(c.Request.Context(), planID)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondRead(c, http.StatusOK, toDetailResponse(detail))
}

// createVersion handles POST /api/v1/admin/financing-plans/{plan_id}/versions.
//
//	@Summary		Create the next draft version of a plan
//	@Description	T
//	@Description	h
//	@Description	e
//	@Description
//	@Description	s
//	@Description	c
//	@Description	h
//	@Description	e
//	@Description	d
//	@Description	u
//	@Description	l
//	@Description	e
//	@Description
//	@Description	i
//	@Description	s
//	@Description
//	@Description	o
//	@Description	p
//	@Description	t
//	@Description	i
//	@Description	o
//	@Description	n
//	@Description	a
//	@Description	l
//	@Description	;
//	@Description
//	@Description	w
//	@Description	h
//	@Description	e
//	@Description	n
//	@Description
//	@Description	o
//	@Description	m
//	@Description	i
//	@Description	t
//	@Description	t
//	@Description	e
//	@Description	d
//	@Description
//	@Description	t
//	@Description	h
//	@Description	e
//	@Description
//	@Description	c
//	@Description	a
//	@Description	n
//	@Description	o
//	@Description	n
//	@Description	i
//	@Description	c
//	@Description	a
//	@Description	l
//	@Description
//	@Description	m
//	@Description	o
//	@Description	n
//	@Description	t
//	@Description	h
//	@Description	l
//	@Description	y
//	@Description
//	@Description	s
//	@Description	c
//	@Description	h
//	@Description	e
//	@Description	d
//	@Description	u
//	@Description	l
//	@Description	e
//	@Description
//	@Description	i
//	@Description	s
//	@Description
//	@Description	d
//	@Description	e
//	@Description	r
//	@Description	i
//	@Description	v
//	@Description	e
//	@Description	d
//	@Description	.
//	@Description
//	@Description	D
//	@Description	r
//	@Description	a
//	@Description	f
//	@Description	t
//	@Description	s
//	@Description
//	@Description	a
//	@Description	r
//	@Description	e
//	@Description
//	@Description	n
//	@Description	o
//	@Description	t
//	@Description
//	@Description	u
//	@Description	s
//	@Description	a
//	@Description	b
//	@Description	l
//	@Description	e
//	@Description
//	@Description	u
//	@Description	n
//	@Description	t
//	@Description	i
//	@Description	l
//	@Description
//	@Description	p
//	@Description	u
//	@Description	b
//	@Description	l
//	@Description	i
//	@Description	s
//	@Description	h
//	@Description	e
//	@Description	d
//	@Description
//	@Description	a
//	@Description	n
//	@Description	d
//	@Description
//	@Description	a
//	@Description	c
//	@Description	t
//	@Description	i
//	@Description	v
//	@Description	a
//	@Description	t
//	@Description	e
//	@Description	d
//	@Description	.
//	@Description	Requires bnpl:financingplans:manage:any.
//	@Tags			Financing Plans Admin
//	@Accept			json
//	@Produce		json
//	@Param			plan_id	path	string	true	"Financing plan UUID"	format(uuid)
//	@Param			body	body	createVersionRequest	true	"Request body"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:financingplans:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		201	{object}	VersionSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		201	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		201	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		201	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/financing-plans/{plan_id}/versions [post]
func (rs *resource) createVersion(c *gin.Context) {
	planID, ok := planIDParam(c)
	if !ok {
		return
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return
	}

	var req createVersionRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	version, err := rs.uc.CreateVersion(c.Request.Context(), financingplanuc.CreateVersionInput{
		PlanID:                 planID,
		InstallmentCount:       req.InstallmentCount,
		InitialPaymentRequired: req.InitialPaymentRequired,
		Schedule:               req.Schedule,
		Actor:                  actor,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondWrite(c, http.StatusCreated, toVersionResponse(version))
}

// getVersion handles GET /api/v1/admin/financing-plans/{plan_id}/versions/{version_id}.
//
//	@Summary		Get one financing plan version
//	@Description	Requires bnpl:financingplans:read:any.
//	@Tags			Financing Plans Admin
//	@Produce		json
//	@Param			plan_id	path	string	true	"Financing plan UUID"	format(uuid)
//	@Param			version_id	path	string	true	"Financing plan version UUID"	format(uuid)
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:financingplans:read:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	VersionSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/financing-plans/{plan_id}/versions/{version_id} [get]
func (rs *resource) getVersion(c *gin.Context) {
	planID, ok := planIDParam(c)
	if !ok {
		return
	}

	versionID, ok := versionIDParam(c)
	if !ok {
		return
	}

	version, err := rs.uc.GetVersion(c.Request.Context(), planID, versionID)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondRead(c, http.StatusOK, toVersionResponse(version))
}

// publish handles POST /api/v1/admin/financing-plans/{plan_id}/versions/{version_id}/publish.
//
//	@Summary		Publish a version, making it immutable
//	@Description	P
//	@Description	u
//	@Description	b
//	@Description	l
//	@Description	i
//	@Description	c
//	@Description	a
//	@Description	t
//	@Description	i
//	@Description	o
//	@Description	n
//	@Description
//	@Description	i
//	@Description	s
//	@Description
//	@Description	o
//	@Description	n
//	@Description	e
//	@Description	-
//	@Description	t
//	@Description	i
//	@Description	m
//	@Description	e
//	@Description	;
//	@Description
//	@Description	p
//	@Description	u
//	@Description	b
//	@Description	l
//	@Description	i
//	@Description	s
//	@Description	h
//	@Description	i
//	@Description	n
//	@Description	g
//	@Description
//	@Description	a
//	@Description	g
//	@Description	a
//	@Description	i
//	@Description	n
//	@Description
//	@Description	r
//	@Description	e
//	@Description	t
//	@Description	u
//	@Description	r
//	@Description	n
//	@Description	s
//	@Description
//	@Description	4
//	@Description	0
//	@Description	9
//	@Description	.
//	@Description
//	@Description	I
//	@Description	t
//	@Description
//	@Description	d
//	@Description	o
//	@Description	e
//	@Description	s
//	@Description
//	@Description	n
//	@Description	o
//	@Description	t
//	@Description
//	@Description	c
//	@Description	h
//	@Description	a
//	@Description	n
//	@Description	g
//	@Description	e
//	@Description
//	@Description	w
//	@Description	h
//	@Description	i
//	@Description	c
//	@Description	h
//	@Description
//	@Description	v
//	@Description	e
//	@Description	r
//	@Description	s
//	@Description	i
//	@Description	o
//	@Description	n
//	@Description
//	@Description	f
//	@Description	i
//	@Description	n
//	@Description	a
//	@Description	n
//	@Description	c
//	@Description	i
//	@Description	n
//	@Description	g
//	@Description
//	@Description	u
//	@Description	s
//	@Description	e
//	@Description	s
//	@Description	.
//	@Description	Requires bnpl:financingplans:manage:any.
//	@Tags			Financing Plans Admin
//	@Produce		json
//	@Param			plan_id	path	string	true	"Financing plan UUID"	format(uuid)
//	@Param			version_id	path	string	true	"Financing plan version UUID"	format(uuid)
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:financingplans:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	VersionSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/financing-plans/{plan_id}/versions/{version_id}/publish [post]
func (rs *resource) publish(c *gin.Context) {
	planID, ok := planIDParam(c)
	if !ok {
		return
	}

	versionID, ok := versionIDParam(c)
	if !ok {
		return
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return
	}

	version, err := rs.uc.PublishVersion(c.Request.Context(), financingplanuc.PublishVersionInput{
		PlanID:    planID,
		VersionID: versionID,
		Actor:     actor,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondWrite(c, http.StatusOK, toVersionResponse(version))
}

// activate handles POST /api/v1/admin/financing-plans/{plan_id}/versions/{version_id}/activate.
//
//	@Summary		Activate a plan on a published version
//	@Description	S
//	@Description	e
//	@Description	t
//	@Description	s
//	@Description
//	@Description	t
//	@Description	h
//	@Description	e
//	@Description
//	@Description	p
//	@Description	l
//	@Description	a
//	@Description	n
//	@Description
//	@Description	c
//	@Description	u
//	@Description	r
//	@Description	r
//	@Description	e
//	@Description	n
//	@Description	t
//	@Description
//	@Description	v
//	@Description	e
//	@Description	r
//	@Description	s
//	@Description	i
//	@Description	o
//	@Description	n
//	@Description
//	@Description	a
//	@Description	n
//	@Description	d
//	@Description
//	@Description	m
//	@Description	a
//	@Description	r
//	@Description	k
//	@Description	s
//	@Description
//	@Description	t
//	@Description	h
//	@Description	e
//	@Description
//	@Description	p
//	@Description	l
//	@Description	a
//	@Description	n
//	@Description
//	@Description	a
//	@Description	c
//	@Description	t
//	@Description	i
//	@Description	v
//	@Description	e
//	@Description	.
//	@Description
//	@Description	R
//	@Description	e
//	@Description	p
//	@Description	e
//	@Description	a
//	@Description	t
//	@Description
//	@Description	w
//	@Description	i
//	@Description	t
//	@Description	h
//	@Description
//	@Description	a
//	@Description
//	@Description	n
//	@Description	e
//	@Description	w
//	@Description	e
//	@Description	r
//	@Description
//	@Description	p
//	@Description	u
//	@Description	b
//	@Description	l
//	@Description	i
//	@Description	s
//	@Description	h
//	@Description	e
//	@Description	d
//	@Description
//	@Description	v
//	@Description	e
//	@Description	r
//	@Description	s
//	@Description	i
//	@Description	o
//	@Description	n
//	@Description
//	@Description	t
//	@Description	o
//	@Description
//	@Description	m
//	@Description	o
//	@Description	v
//	@Description	e
//	@Description
//	@Description	a
//	@Description	n
//	@Description
//	@Description	a
//	@Description	c
//	@Description	t
//	@Description	i
//	@Description	v
//	@Description	e
//	@Description
//	@Description	p
//	@Description	l
//	@Description	a
//	@Description	n
//	@Description	.
//	@Description
//	@Description	D
//	@Description	r
//	@Description	a
//	@Description	f
//	@Description	t
//	@Description
//	@Description	v
//	@Description	e
//	@Description	r
//	@Description	s
//	@Description	i
//	@Description	o
//	@Description	n
//	@Description	s
//	@Description
//	@Description	a
//	@Description	n
//	@Description	d
//	@Description
//	@Description	r
//	@Description	e
//	@Description	t
//	@Description	i
//	@Description	r
//	@Description	e
//	@Description	d
//	@Description
//	@Description	p
//	@Description	l
//	@Description	a
//	@Description	n
//	@Description	s
//	@Description
//	@Description	a
//	@Description	r
//	@Description	e
//	@Description
//	@Description	r
//	@Description	e
//	@Description	j
//	@Description	e
//	@Description	c
//	@Description	t
//	@Description	e
//	@Description	d
//	@Description
//	@Description	w
//	@Description	i
//	@Description	t
//	@Description	h
//	@Description
//	@Description	4
//	@Description	0
//	@Description	9
//	@Description	.
//	@Description	Requires bnpl:financingplans:manage:any.
//	@Tags			Financing Plans Admin
//	@Produce		json
//	@Param			plan_id	path	string	true	"Financing plan UUID"	format(uuid)
//	@Param			version_id	path	string	true	"Financing plan version UUID"	format(uuid)
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:financingplans:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	PlanSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/financing-plans/{plan_id}/versions/{version_id}/activate [post]
func (rs *resource) activate(c *gin.Context) {
	planID, ok := planIDParam(c)
	if !ok {
		return
	}

	versionID, ok := versionIDParam(c)
	if !ok {
		return
	}

	plan, err := rs.uc.ActivatePlan(c.Request.Context(), financingplanuc.ActivatePlanInput{
		PlanID:    planID,
		VersionID: versionID,
	})
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondWrite(c, http.StatusOK, toPlanResponse(plan))
}

// retire handles POST /api/v1/admin/financing-plans/{plan_id}/retire.
//
//	@Summary		Retire a financing plan
//	@Description	R
//	@Description	e
//	@Description	t
//	@Description	i
//	@Description	r
//	@Description	e
//	@Description	m
//	@Description	e
//	@Description	n
//	@Description	t
//	@Description
//	@Description	i
//	@Description	s
//	@Description
//	@Description	t
//	@Description	e
//	@Description	r
//	@Description	m
//	@Description	i
//	@Description	n
//	@Description	a
//	@Description	l
//	@Description
//	@Description	a
//	@Description	n
//	@Description	d
//	@Description
//	@Description	i
//	@Description	d
//	@Description	e
//	@Description	m
//	@Description	p
//	@Description	o
//	@Description	t
//	@Description	e
//	@Description	n
//	@Description	t
//	@Description	.
//	@Description
//	@Description	V
//	@Description	e
//	@Description	r
//	@Description	s
//	@Description	i
//	@Description	o
//	@Description	n
//	@Description	s
//	@Description
//	@Description	s
//	@Description	t
//	@Description	a
//	@Description	y
//	@Description
//	@Description	r
//	@Description	e
//	@Description	a
//	@Description	d
//	@Description	a
//	@Description	b
//	@Description	l
//	@Description	e
//	@Description
//	@Description	f
//	@Description	o
//	@Description	r
//	@Description
//	@Description	h
//	@Description	i
//	@Description	s
//	@Description	t
//	@Description	o
//	@Description	r
//	@Description	y
//	@Description	.
//	@Description	Requires bnpl:financingplans:manage:any.
//	@Tags			Financing Plans Admin
//	@Produce		json
//	@Param			plan_id	path	string	true	"Financing plan UUID"	format(uuid)
//	@Param			x-auth-subject-id	header	string	true	"Authenticated administrator subject UUID issued by Identity Service"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business-context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:financingplans:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Request-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Param			X-Correlation-Id	header	string	false	"Optional; reused when present otherwise generated. Always returned."
//	@Success		200	{object}	PlanSuccessSchema
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		422	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		200	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		400	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		401	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		403	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		404	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		409	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		422	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Trace-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Request-Id	"Always set: reuse inbound value or generate"
//	@Header		500	{string}	X-Correlation-Id	"Always set: reuse inbound value or generate"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/financing-plans/{plan_id}/retire [post]
func (rs *resource) retire(c *gin.Context) {
	planID, ok := planIDParam(c)
	if !ok {
		return
	}

	plan, err := rs.uc.RetirePlan(c.Request.Context(), planID)
	if err != nil {
		serdser.SerErr(c, err)

		return
	}

	respondWrite(c, http.StatusOK, toPlanResponse(plan))
}
