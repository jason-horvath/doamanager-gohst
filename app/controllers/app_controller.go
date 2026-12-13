package controllers

import (
	"gohst/internal/controllers"
	"gohst/internal/render"
	"net/http"
)

// AppController provides application-specific functionality that extends the framework's BaseController.
// This is the base controller for all application controllers and should be embedded rather than used directly.
//
// Usage:
//
//	type AuthController struct {
//	    *AppController
//	}
//
//	func NewAuthController() *AuthController {
//	    return &AuthController{
//	        AppController: NewAppController(),
//	    }
//	}
//
// AppController adds application-level functionality on top of the framework's BaseController,
// such as custom logging, app-specific middleware, and business logic helpers.
// All application controllers should embed AppController to maintain consistency
// and gain access to both framework and application-level functionality.
type AppController struct {
	*controllers.BaseController
	workspace bool
}

// NewAppController creates a new AppController instance.
// This should typically be called from other controller constructors rather than used directly.
func NewAppController() *AppController {
	app := &AppController{
		BaseController: controllers.NewBaseController(),
	}

	return app
}

func (c *AppController) Render(w http.ResponseWriter, r *http.Request, page render.Page) {
	if c.workspace {
		page.Assets = append(page.Assets, "assets/js/components/notifications.ts", "assets/js/components/downloads-status.ts")
	}
	c.BaseController.Render(w, r, page)
}

func (c *AppController) SetWorkspaceLayout() {
	c.workspace = true
	c.View.SetLayout("layouts/workspace")
}
