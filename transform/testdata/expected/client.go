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
func Foo(client *Client, a string) (string, error) {
	// client.Bar( in a comment must stay untouched.
	s := "client.Bar(" + a
	return Bar(client, client.Promoted(s))
}

func Bar(client *Client, a string) (string, error) {
	var o Other
	return o.Run(a), nil
}

func FooWithContext(ctx context.Context, client *Client, a string) (string, error) {
	return BarWithContext(ctx, client, a)
}

func BarWithContext(ctx context.Context, client *Client, a string) (string, error) {
	return client.Promoted(a), ctx.Err()
}

func ByValue(client Client, a string) string { return a }

func Use(c Client, p *Client) {
	_ = ByValue(c, "a")
	_ = ByValue(*p, "a")
	_, _ = Foo(&c, "a")
	_, _ = Foo(p, "a")
}
