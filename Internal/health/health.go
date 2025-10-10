package health

import "github.com/gofiber/fiber/v2"

func Health(c *fiber.Ctx) error {
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"status": "Server is Up and Running",
	})
}

func Readiness(c *fiber.Ctx) error {
	// Add DB checks, cache checks etc here.
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"ready": true,
	})
}
