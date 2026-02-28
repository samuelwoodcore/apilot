package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

type User struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type CreateUserRequest struct {
	Name      string            `json:"name" binding:"required"`
	Email     string            `json:"email" binding:"required,email"`
	Phone     string            `json:"phone"`
	Address   string            `json:"address"`
	Metadata  map[string]string `json:"metadata"`
	Tags      []string          `json:"tags"`
	Roles     []string          `json:"roles"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

type UpdateUserRequest struct {
	Name string `json:"name"`
}

type PatchUserRequest struct {
	Name    string `json:"name"`
	Email   string `json:"email"`
	Phone   string `json:"phone"`
	Address string `json:"address"`
}
type RequestHeaders struct {
	RequestID string `header:"X-Request-Id" binding:"required"`
}

type UserResponse struct {
	Success       bool              `json:"success"`
	Message       string            `json:"message"`
	Data          User              `json:"data"`
	Metadata      map[string]string `json:"metadata"`
	Tags          []string          `json:"tags"`
	Roles         []string          `json:"roles"`
	Permissions   []string          `json:"permissions"`
	Groups        []string          `json:"groups"`
	Projects      []string          `json:"projects"`
	Organizations []string          `json:"organizations"`
	Teams         []string          `json:"teams"`
}

func registerUserRoutes(g *gin.RouterGroup) {
	users := []User{{ID: 1, Name: "Sam", Email: "sam@example.com"}}
	ug := g.Group("/users")

	ug.GET("", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": users})
	})

	ug.GET("/:id", func(c *gin.Context) {
		id, _ := strconv.Atoi(c.Param("id"))
		for _, u := range users {
			if u.ID == id {
				c.JSON(http.StatusOK, UserResponse{Success: true, Message: "user found", Data: u})
				return
			}
		}
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "not found"})
	})

	ug.POST("", func(c *gin.Context) {
		var headers RequestHeaders
		if err := c.ShouldBindHeader(&headers); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "missing X-Request-Id header"})
			return
		}

		var payload CreateUserRequest
		if err := c.ShouldBindJSON(&payload); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "bad payload"})
			return
		}

		created := User{ID: len(users) + 1, Name: payload.Name, Email: payload.Email}
		users = append(users, created)
		c.JSON(http.StatusCreated, UserResponse{Success: true, Message: "created", Data: created})
	})

	ug.PUT("/:id", func(c *gin.Context) {
		var payload UpdateUserRequest
		if err := c.ShouldBindJSON(&payload); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "bad payload"})
			return
		}

		id, _ := strconv.Atoi(c.Param("id"))
		for i := range users {
			if users[i].ID == id {
				if payload.Name != "" {
					users[i].Name = payload.Name
				}
				c.JSON(http.StatusOK, UserResponse{Success: true, Message: "updated", Data: users[i]})
				return
			}
		}
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "not found"})
	})

	ug.DELETE("/:id", func(c *gin.Context) {
		id, _ := strconv.Atoi(c.Param("id"))
		filtered := make([]User, 0, len(users))
		for _, u := range users {
			if u.ID != id {
				filtered = append(filtered, u)
			}
		}
		users = filtered
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "deleted"})
	})
	ug.PATCH("/:id", func(c *gin.Context) {
		var payload PatchUserRequest
		if err := c.ShouldBindJSON(&payload); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "bad payload"})
			return
		}

		id, _ := strconv.Atoi(c.Param("id"))
		for i := range users {
			if users[i].ID == id {
				if payload.Name != "" {
					users[i].Name = payload.Name
					users[i].Email = "updated@example.com"
				}
				c.JSON(http.StatusOK, UserResponse{Success: true, Message: "updated", Data: users[i]})
				return
			}
		}
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "not found"})
	})
}
