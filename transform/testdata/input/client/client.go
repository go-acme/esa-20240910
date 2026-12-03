package client

import "context"

type Base struct{}

func (b *Base) Promoted(a string) string { return a }

type Other struct{}

func (o *Other) Run(a string) string { return a }

type Client struct {
	Base
	name string
}

func NewClient() (*Client, error) {
	client := new(Client)
	err := client.Init("x")
	return client, err
}

func (client *Client) Init(name string) (_err error) {
	client.name = name
	return nil
}

// Foo is documented.
func (client *Client) Foo(a string) (string, error) {
	// client.Bar( in a comment must stay untouched.
	s := "client.Bar(" + a
	return client.Bar(client.Promoted(s))
}

func (client *Client) Bar(a string) (string, error) {
	var o Other
	return o.Run(a), nil
}

func (client *Client) FooWithContext(ctx context.Context, a string) (string, error) {
	return client.BarWithContext(ctx, a)
}

func (client *Client) BarWithContext(ctx context.Context, a string) (string, error) {
	return client.Promoted(a), ctx.Err()
}

func (client Client) ByValue(a string) string { return a }

func Use(c Client, p *Client) {
	_ = c.ByValue("a")
	_ = p.ByValue("a")
	_, _ = c.Foo("a")
	_, _ = p.Foo("a")
}
