package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	usecaseInterfaces "github.com/rohit221990/mandi-backend/pkg/usecase/interfaces"
)

type PosterNudgeAdminHandler struct {
	uc usecaseInterfaces.PosterNudgeUseCase
}

func NewPosterNudgeAdminHandler(uc usecaseInterfaces.PosterNudgeUseCase) *PosterNudgeAdminHandler {
	return &PosterNudgeAdminHandler{uc: uc}
}

func (h *PosterNudgeAdminHandler) GetStats(c *gin.Context) {
	stats, err := h.uc.Stats(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": stats})
}

func (h *PosterNudgeAdminHandler) RunSweep(c *gin.Context) {
	result, err := h.uc.RunSweep(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": result})
}
