package handlers

// A base de fusos vai dentro do binário. O dia do painel (fusoDoPainel), o
// "HOJE é" do agente e o horário comercial dependem de time.LoadLocation, que
// falha em imagem sem /usr/share/zoneinfo — e a falha não quebra nada à vista:
// o relógio volta a ser o de UTC em silêncio.
import _ "time/tzdata"
