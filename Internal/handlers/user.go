package handlers

import (
	"NovaRushOptimiseServer/Internal/db"
	"NovaRushOptimiseServer/Internal/models"

	"github.com/gofiber/fiber/v2"
)

type UserRequest struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

func UserPostController(db *db.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var req UserRequest
		if err := c.BodyParser(&req); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "invalid request body",
			})
		}

		// Create a models.User instance
		user := models.User{
			Name:  req.Name,
			Email: req.Email,
		}

		// Save to BadgerDB
		if err := db.SaveUser(user); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "failed to save user: " + err.Error(),
			})
		}

		return c.JSON(fiber.Map{
			"message": "User created",
			"name":    req.Name,
			"email":   req.Email,
		})
	}
}
