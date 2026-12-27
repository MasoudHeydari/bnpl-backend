package policymanagementrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

func invalid(c *gin.Context, err error) { serdser.SerErr(c, cerr.InvalidArgument(err)) }
