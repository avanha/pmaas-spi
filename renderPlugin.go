package spi

import (
	"net/http"
)

type IPMAASRenderPlugin interface {
	IPMAASPlugin
	RenderList(w http.ResponseWriter, r *http.Request, options RenderListOptions, items []interface{})

	// RenderDetail renders the page of a single entity, in the plugin's layout, with the body its type's detail renderer gives
	// (see IPMAASContainer.GetEntityDetailRenderer). It is the detail page's RenderList.
	RenderDetail(w http.ResponseWriter, r *http.Request, options RenderDetailOptions, detail EntityDetail)
}
